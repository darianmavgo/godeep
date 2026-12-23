// Package woff2 unpacks WOFF 2.0 web fonts (W3C "WOFF File Format 2.0") to
// the TrueType or OpenType files they were made from.
package woff2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"sort"

	"github.com/andybalholm/brotli"
)

// maxSize bounds an unpacked font.
const maxSize = 64 << 20

var errBad = errors.New("woff2: damaged font")

// Is reports whether b starts like a WOFF 2.0 file.
func Is(b []byte) bool { return len(b) >= 4 && string(b[:4]) == "wOF2" }

const knownTags = "cmapheadhheahmtxmaxpnameOS/2postcvt fpgmglyflocaprepCFF VORGEBDTEBLCgasphdmxkernLTSHPCLTVDMXvheavmtxBASEGDEFGPOSGSUBEBSCJSTFMATHCBDTCBLCCOLRCPALSVG sbixacntavarbdatblocbslncvarfdscfeatfmtxfvargvarhstyjustlcarmortmorxopbdproptrakZapfSilfGlatGlocFeatSill"

type table struct {
	tag         string
	transformed bool
	size        int // in the stream
	data        []byte
}

// reader reads big-endian numbers. Past the end it sets bad and gives zeros.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.bad = true
		r.b = nil
		return nil
	}
	out := r.b[:n:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() int {
	if b := r.take(1); b != nil {
		return int(b[0])
	}
	return 0
}

func (r *reader) u16() int {
	if b := r.take(2); b != nil {
		return int(binary.BigEndian.Uint16(b))
	}
	return 0
}

func (r *reader) u32() int {
	if b := r.take(4); b != nil {
		return int(binary.BigEndian.Uint32(b))
	}
	return 0
}

// base128 reads a UIntBase128.
func (r *reader) base128() int {
	v := 0
	for i := range 5 {
		c := r.u8()
		if i == 0 && c == 0x80 || v > maxSize {
			break
		}
		v = v<<7 | c&0x7f
		if c&0x80 == 0 {
			return v
		}
	}
	r.bad = true
	return 0
}

// short reads a 255UInt16.
func (r *reader) short() int {
	switch c := r.u8(); c {
	case 253:
		return r.u16()
	case 254:
		return r.u8() + 506
	case 255:
		return r.u8() + 253
	default:
		return c
	}
}

// Decode returns the font in b as a TrueType or OpenType file. Its table
// checksums are left zero.
func Decode(b []byte) ([]byte, error) {
	if !Is(b) {
		return nil, errors.New("woff2: not a WOFF 2.0 font")
	}
	r := &reader{b: b[4:]}
	flavor := r.take(4)
	r.u32() // length
	count := r.u16()
	r.take(6) // reserved, totalSfntSize
	packed := r.u32()
	r.take(24) // version, metadata, private data
	if string(flavor) == "ttcf" {
		return nil, errors.New("woff2: font collections aren't supported")
	}
	tables := make([]*table, 0, min(count, 64))
	total := 0
	for range count {
		flags := r.u8()
		t := &table{}
		if i := flags & 63; i == 63 {
			t.tag = string(r.take(4))
		} else {
			t.tag = knownTags[4*i:][:4]
		}
		t.size = r.base128()
		t.transformed = flags>>6 != 0
		if t.tag == "glyf" || t.tag == "loca" {
			t.transformed = flags>>6 != 3
		}
		if t.transformed {
			t.size = r.base128()
		}
		if total += t.size; r.bad || total > maxSize {
			return nil, errBad
		}
		tables = append(tables, t)
	}
	stream := r.take(packed)
	if r.bad {
		return nil, errBad
	}
	raw := make([]byte, total)
	if _, err := io.ReadFull(brotli.NewReader(bytes.NewReader(stream)), raw); err != nil {
		return nil, errBad
	}
	byTag := map[string]*table{}
	for _, t := range tables {
		t.data, raw = raw[:t.size:t.size], raw[t.size:]
		byTag[t.tag] = t
	}

	var left []int // each glyph's least x, when glyf was transformed
	if g := byTag["glyf"]; g != nil && g.transformed {
		loca, head := byTag["loca"], byTag["head"]
		if loca == nil || head == nil || len(head.data) < 54 {
			return nil, errBad
		}
		var ok bool
		if g.data, loca.data, left, ok = glyphs(g.data); !ok {
			return nil, errBad
		}
		binary.BigEndian.PutUint16(head.data[50:], 1) // loca has 32-bit offsets
	}
	if h := byTag["hmtx"]; h != nil && h.transformed {
		hhea := byTag["hhea"]
		if hhea == nil || len(hhea.data) < 36 || left == nil {
			return nil, errBad
		}
		var ok bool
		if h.data, ok = metrics(h.data, int(binary.BigEndian.Uint16(hhea.data[34:])), left); !ok {
			return nil, errBad
		}
	}
	return sfnt(flavor, tables), nil
}

// sfnt puts a font file together.
func sfnt(flavor []byte, tables []*table) []byte {
	sort.SliceStable(tables, func(i, j int) bool { return tables[i].tag < tables[j].tag })
	n := len(tables)
	search, sel := 16, 0
	for search*2 <= 16*n {
		search, sel = search*2, sel+1
	}
	be := binary.BigEndian
	out := append([]byte(nil), flavor...)
	out = be.AppendUint16(out, uint16(n))
	out = be.AppendUint16(out, uint16(search))
	out = be.AppendUint16(out, uint16(sel))
	out = be.AppendUint16(out, uint16(16*n-search))
	at := 12 + 16*n
	for _, t := range tables {
		out = append(out, t.tag...)
		out = be.AppendUint32(out, 0)
		out = be.AppendUint32(out, uint32(at))
		out = be.AppendUint32(out, uint32(len(t.data)))
		at += (len(t.data) + 3) &^ 3
	}
	for _, t := range tables {
		out = append(out, t.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// metrics undoes the hmtx transform: side bearings that equal the glyph's
// least x were left out.
func metrics(b []byte, long int, left []int) ([]byte, bool) {
	r := &reader{b: b}
	flags := r.u8()
	if long < 1 || long > len(left) {
		return nil, false
	}
	advances := &reader{b: r.take(2 * long)}
	var out []byte
	for i, x := range left {
		if i < long {
			out = binary.BigEndian.AppendUint16(out, uint16(advances.u16()))
		}
		if i < long && flags&1 == 0 || i >= long && flags&2 == 0 {
			x = r.u16()
		}
		out = binary.BigEndian.AppendUint16(out, uint16(x))
	}
	return out, !r.bad && !advances.bad
}

// glyphs undoes the glyf transform. It returns glyf, a loca with 32-bit
// offsets, and each glyph's least x.
func glyphs(b []byte) (glyf, loca []byte, left []int, ok bool) {
	be := binary.BigEndian
	r := &reader{b: b}
	r.u16()
	options, count := r.u16(), r.u16()
	r.u16() // the original loca's format
	var size [7]int
	for i := range size {
		size[i] = r.u32()
	}
	var s [7]*reader
	for i := range s {
		s[i] = &reader{b: r.take(size[i])}
	}
	contours, points, flags, coords, composite, boxes, code := s[0], s[1], s[2], s[3], s[4], s[5], s[6]
	hasBox := boxes.take((count + 31) / 32 * 4)
	var overlap []byte
	if options&1 != 0 {
		overlap = r.take((count + 7) / 8)
	}
	if r.bad || boxes.bad {
		return nil, nil, nil, false
	}
	bit := func(b []byte, i int) bool { return b != nil && b[i/8]&(0x80>>(i%8)) != 0 }

	left = make([]int, count)
	loca = make([]byte, 0, 4*count+4)
	for g := range count {
		loca = be.AppendUint32(loca, uint32(len(glyf)))
		n := int(int16(contours.u16()))
		if n == 0 {
			if bit(hasBox, g) {
				return nil, nil, nil, false
			}
			continue
		}
		start := len(glyf)
		glyf = be.AppendUint16(glyf, uint16(n))
		glyf = append(glyf, make([]byte, 8)...) // the box
		if n < 0 {
			if !bit(hasBox, g) {
				return nil, nil, nil, false
			}
			glyf = component(glyf, composite, coords, code)
		} else {
			var box [4]int
			glyf, box = simple(glyf, n, bit(overlap, g), points, flags, coords, code)
			for i, v := range box {
				be.PutUint16(glyf[start+2+2*i:], uint16(v))
			}
		}
		if bit(hasBox, g) {
			copy(glyf[start+2:start+10], boxes.take(8))
		}
		left[g] = int(int16(be.Uint16(glyf[start+2:])))
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
		for _, r := range s {
			if r.bad {
				return nil, nil, nil, false
			}
		}
		if len(glyf) > maxSize {
			return nil, nil, nil, false
		}
	}
	return glyf, be.AppendUint32(loca, uint32(len(glyf))), left, !contours.bad
}

// component copies a glyph made of others.
func component(out []byte, in, coords, code *reader) []byte {
	instructions := false
	for more := true; more && !in.bad; {
		head := in.take(4)
		if head == nil {
			break
		}
		f := int(binary.BigEndian.Uint16(head))
		n := 2
		if f&1 != 0 { // the arguments are words
			n = 4
		}
		switch {
		case f&8 != 0: // one scale
			n += 2
		case f&0x40 != 0: // two
			n += 4
		case f&0x80 != 0: // a matrix
			n += 8
		}
		out = append(append(out, head...), in.take(n)...)
		instructions = instructions || f&0x100 != 0
		more = f&0x20 != 0
	}
	if instructions {
		n := coords.short()
		out = binary.BigEndian.AppendUint16(out, uint16(n))
		out = append(out, code.take(n)...)
	}
	return out
}

// simple rebuilds an outline of n contours, and returns its bounding box.
func simple(out []byte, n int, overlap bool, points, flags, coords, code *reader) ([]byte, [4]int) {
	be := binary.BigEndian
	total := 0
	for range n {
		total += points.short()
		if points.bad || total > 0xffff {
			points.bad = true
			return out, [4]int{}
		}
		out = be.AppendUint16(out, uint16(total-1))
	}
	fl := flags.take(total)
	if flags.bad {
		return out, [4]int{}
	}
	outFlags := make([]byte, 0, total)
	var xs, ys []byte
	var x, y int
	var box [4]int
	for i, f := range fl {
		dx, dy := triplet(int(f&0x7f), coords)
		x, y = x+dx, y+dy
		var of byte
		if f&0x80 == 0 {
			of = 1 // on the curve
		}
		if i == 0 && overlap {
			of |= 0x40
		}
		if dx == 0 {
			of |= 0x10
		} else {
			xs = be.AppendUint16(xs, uint16(dx))
		}
		if dy == 0 {
			of |= 0x20
		} else {
			ys = be.AppendUint16(ys, uint16(dy))
		}
		outFlags = append(outFlags, of)
		if i == 0 {
			box = [4]int{x, y, x, y}
		}
		box = [4]int{min(box[0], x), min(box[1], y), max(box[2], x), max(box[3], y)}
	}
	size := coords.short()
	out = be.AppendUint16(out, uint16(size))
	out = append(out, code.take(size)...)
	return append(append(append(out, outFlags...), xs...), ys...), box
}

// triplet reads one point's distance from the last (section 5.2 of the
// specification).
func triplet(f int, in *reader) (dx, dy int) {
	sign := func(f, v int) int {
		if f&1 != 0 {
			return v
		}
		return -v
	}
	switch {
	case f < 10:
		return 0, sign(f, f&14<<7+in.u8())
	case f < 20:
		return sign(f, (f-10)&14<<7+in.u8()), 0
	case f < 84:
		a, b := f-20, in.u8()
		return sign(f, 1+a&0x30+b>>4), sign(f>>1, 1+a&0x0c<<2+b&15)
	case f < 120:
		a := f - 84
		return sign(f, 1+a/12<<8+in.u8()), sign(f>>1, 1+a%12>>2<<8+in.u8())
	case f < 124:
		a, b, c := in.u8(), in.u8(), in.u8()
		return sign(f, a<<4+b>>4), sign(f>>1, b&15<<8+c)
	}
	dx = in.u16()
	return sign(f, dx), sign(f>>1, in.u16())
}
