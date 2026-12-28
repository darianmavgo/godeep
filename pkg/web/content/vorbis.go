package content

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"

	"github.com/jfreymuth/vorbis"

	"github.com/darianmavgo/puremedia/mp4"
)

var errVorbis = errors.New("vorbis: damaged headers")

// vorbisSetup is what a stream's headers say about its packets.
type vorbisSetup struct {
	rate, channels int
	blocks         [2]int
	long           []bool // whether a packet of each mode is a long one
	setup          []byte // the third header, as the decoder reads it right
}

// readVorbisSetup reads the first and the third header. The decoder trusts
// them: their numbers can make it take all memory or never end, so what no
// encoder writes is refused here.
func readVorbisSetup(ident, setup []byte) (v vorbisSetup, err error) {
	if len(ident) < 30 || string(ident[:7]) != "\x01vorbis" || len(setup) < 8 || string(setup[:7]) != "\x05vorbis" {
		return v, errVorbis
	}
	v.channels, v.rate = int(ident[11]), int(binary.LittleEndian.Uint32(ident[12:]))
	v.blocks = [2]int{1 << (ident[28] & 15), 1 << (ident[28] >> 4)}
	if v.channels < 1 || v.channels > 32 || v.rate < 1000 || v.rate > 384000 || v.blocks[0] < 64 || v.blocks[1] < v.blocks[0] || v.blocks[1] > 8192 {
		return v, errVorbis
	}
	r := &vorbisBits{b: setup[7:]}
	entries, values := 0, 0
	for range r.read(8) + 1 {
		n, vals, err := r.codebook()
		if err != nil {
			return v, err
		}
		if entries, values = entries+n, values+vals; entries > 1<<17 || values > 1<<22 {
			return v, errVorbis
		}
	}

	for range r.read(6) + 1 { // transforms, which no version has
		if r.read(16) != 0 {
			return v, errVorbis
		}
	}
	for range r.read(6) + 1 {
		if err := r.floor(); err != nil {
			return v, err
		}
	}
	for range r.read(6) + 1 {
		if err := r.residue(); err != nil {
			return v, err
		}
	}
	for range r.read(6) + 1 { // mappings
		if r.read(16) != 0 {
			return v, errVorbis
		}
		submaps := 1
		if r.read(1) == 1 {
			submaps = r.read(4) + 1
		}
		if r.read(1) == 1 {
			steps := r.read(8) + 1
			r.at += steps * 2 * bits.Len(uint(v.channels-1))
		}
		if r.read(2) != 0 {
			return v, errVorbis
		}
		if submaps > 1 {
			r.at += 4 * v.channels
		}
		r.at += 24 * submaps
	}
	for range r.read(6) + 1 { // modes
		v.long = append(v.long, r.read(1) == 1)
		if r.read(16) != 0 || r.read(16) != 0 {
			return v, errVorbis
		}
		r.read(8)
	}
	if r.read(1) != 1 { // also when it is cut short
		return v, errVorbis
	}
	v.setup = r.mended(setup)
	return v, nil
}

// block is the length of a packet's block, 0 if it isn't sound.
func (v *vorbisSetup) block(packet []byte) int {
	if len(packet) == 0 || packet[0]&1 != 0 {
		return 0
	}
	mode := int(packet[0]>>1) & (1<<bits.Len(uint(len(v.long)-1)) - 1)
	if mode >= len(v.long) {
		return 0
	}
	if v.long[mode] {
		return v.blocks[1]
	}
	return v.blocks[0]
}

// vorbisBits reads numbers, their lowest bit first.
type vorbisBits struct {
	b  []byte
	at int
	// empty are where the floors without partitions, which 5.1 has for the
	// subwoofer, have none of the classes that the decoder reads there.
	empty []int
}

func (r *vorbisBits) bit(at int) int {
	if at < 0 || at >= 8*len(r.b) {
		return 0
	}
	return int(r.b[at/8]>>(at%8)) & 1
}

func (r *vorbisBits) read(n int) (v int) {
	for i := range n {
		v |= r.bit(r.at) << i
		r.at++
	}
	return v
}

// codebook passes over one, and returns its entries and its values.
func (r *vorbisBits) codebook() (entries, values int, err error) {
	if r.read(24) != 0x564342 {
		return 0, 0, errVorbis
	}
	dims := r.read(16)
	entries = r.read(24)
	if dims == 0 || entries < 2 || entries > 1<<15 {
		return 0, 0, errVorbis
	}
	used := 0
	if r.read(1) == 0 { // not ordered
		sparse := r.read(1) == 1
		for range entries {
			if !sparse || r.read(1) == 1 {
				r.read(5)
				used++
			}
		}
	} else {
		length := r.read(5) + 1
		for used < entries {
			used += r.read(bits.Len(uint(entries - used)))
			if length++; length > 33 {
				return 0, 0, errVorbis
			}
		}
	}
	lookup := r.read(4)
	if used == 0 || used > entries || lookup > 2 {
		return 0, 0, errVorbis
	}
	if lookup > 0 {
		r.read(32)
		r.read(32)
		width := r.read(4) + 1
		r.read(1)
		if values = entries * dims; values > 1<<22 {
			return 0, 0, errVorbis
		}
		n := values
		if lookup == 1 {
			// the most whose dims-th power is within entries
			for n = 1; within(n+1, dims, entries); n++ {
			}
		}
		r.at += n * width
	}
	if r.at > 8*len(r.b) {
		return 0, 0, errVorbis
	}
	return entries, values, nil
}

func (r *vorbisBits) floor() error {
	switch r.read(16) {
	case 0:
		r.at += 8 + 16 + 16 + 6 + 8
		books := r.read(4) + 1
		r.at += 8 * books
	case 1:
		classes := make([]int, r.read(5))
		most := -1
		for i := range classes {
			classes[i] = r.read(4)
			most = max(most, classes[i])
		}
		if most < 0 {
			r.empty = append(r.empty, r.at)
		}
		var dims [16]int
		for i := range most + 1 {
			dims[i] = r.read(3) + 1
			sub := r.read(2)
			if sub != 0 {
				r.read(8)
			}
			r.at += 8 << sub
		}
		r.read(2)
		width := r.read(4)
		for _, c := range classes {
			r.at += dims[c] * width
		}
	default:
		return errVorbis
	}
	return nil
}

// mended is the header with a class of 13 zeros in each empty place.
func (r *vorbisBits) mended(setup []byte) []byte {
	if len(r.empty) == 0 {
		return setup
	}
	out := make([]byte, 7+(r.at+13*len(r.empty)+7)/8)
	copy(out, setup[:7])
	to := 7 * 8
	for from, empty := 0, r.empty; from < r.at; from++ {
		if len(empty) > 0 && empty[0] == from {
			empty = empty[1:]
			to += 13
		}
		out[to/8] |= byte(r.bit(from) << (to % 8))
		to++
	}
	return out
}

func (r *vorbisBits) residue() error {
	kind, begin, end := r.read(16), r.read(24), r.read(24)
	if kind > 2 || end < begin {
		return errVorbis
	}
	r.read(24)
	classes := r.read(6) + 1
	r.read(8)
	books := 0
	for range classes {
		books += bits.OnesCount(uint(r.read(3)))
		if r.read(1) == 1 {
			books += bits.OnesCount(uint(r.read(5)))
		}
	}
	r.at += 8 * books
	return nil
}

// within reports whether n to the power is at most limit.
func within(n, power, limit int) bool {
	for p := 1; power > 0; power-- {
		if p *= n; p > limit {
			return false
		}
	}
	return true
}

// vorbisConfig puts the three headers together as WebM has them.
func vorbisConfig(h [3][]byte) []byte {
	out := []byte{2}
	for _, b := range h[:2] {
		n := len(b)
		for ; n >= 255; n -= 255 {
			out = append(out, 255)
		}
		out = append(out, byte(n))
	}
	return append(append(append(out, h[0]...), h[1]...), h[2]...)
}

func vorbisHeaders(config []byte) (h [3][]byte, err error) {
	if len(config) < 3 || config[0] != 2 {
		return h, errVorbis
	}
	b := config[1:]
	var size [2]int
	for i := range size {
		for {
			if len(b) == 0 {
				return h, errVorbis
			}
			n := int(b[0])
			b = b[1:]
			size[i] += n
			if n < 255 {
				break
			}
		}
	}
	if size[0]+size[1] > len(b) {
		return h, errVorbis
	}
	return [3][]byte{b[:size[0]], b[size[0] : size[0]+size[1]], b[size[0]+size[1]:]}, nil
}

type vorbisDecoder struct {
	d     vorbis.Decoder
	order []int
}

func newVorbis(t *mp4.Track) (d *vorbisDecoder, rate int, err error) {
	defer func() {
		if p := recover(); p != nil { // on damaged data
			d, err = nil, fmt.Errorf("vorbis: %v", p)
		}
	}()
	h, err := vorbisHeaders(t.Config)
	if err != nil {
		return nil, 0, err
	}
	v, err := readVorbisSetup(h[0], h[2])
	if err != nil {
		return nil, 0, err
	}
	d = &vorbisDecoder{}
	for _, b := range [][]byte{h[0], v.setup} { // not the comments, whose sizes it trusts too
		if err := d.d.ReadHeader(b); err != nil {
			return nil, 0, err
		}
	}
	switch v.channels { // to centre, left, right, the others, subwoofer
	case 3:
		d.order = []int{1, 0, 2}
	case 4:
		d.order = []int{-1, 0, 1, 2, 3}
	case 5, 6:
		d.order = []int{1, 0, 2, 3, 4, 5}[:v.channels]
	case 7:
		d.order = []int{1, 0, 2, 3, 4, 5, 6}
	case 8:
		d.order = []int{1, 0, 2, 3, 4, 5, 6, 7}
	}
	return d, v.rate, nil
}

func (d *vorbisDecoder) Decode(b []byte) (out [][]float32, err error) {
	defer func() {
		if p := recover(); p != nil { // on damaged data
			d.d.Clear()
			out, err = nil, fmt.Errorf("vorbis: %v", p)
		}
	}()
	pcm, err := d.d.Decode(b)
	if err != nil {
		return nil, err
	}
	return reorder(split(pcm, d.d.Channels(), 1), d.order), nil
}

// reorder puts channels in the order aac.Stereo takes; -1 is a silent one.
func reorder(c [][]float32, order []int) [][]float32 {
	if order == nil || len(c) == 0 {
		return c
	}
	out := make([][]float32, len(order))
	for i, from := range order {
		if from < 0 {
			out[i] = make([]float32, len(c[0]))
		} else {
			out[i] = c[from]
		}
	}
	return out
}
