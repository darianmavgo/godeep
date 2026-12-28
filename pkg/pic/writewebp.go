package pic

import (
	"cmp"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"io"
	"math/bits"
	"slices"
)

// maxWebP is the longest side of a WebP picture.
const maxWebP = 1<<14 - 1

// EncodeWebP writes m as a lossless WebP file (RFC 9649). fast takes less time for a
// larger file.
func EncodeWebP(w io.Writer, m image.Image, fast bool) error {
	b := m.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > maxWebP || b.Dy() > maxWebP {
		return errors.New("webp: a side is too long, or 0")
	}
	n, ok := m.(*image.NRGBA)
	if !ok {
		n = image.NewNRGBA(b)
		draw.Draw(n, b, m, b.Min, draw.Src)
	}
	pix, clear := make([]uint32, 0, b.Dx()*b.Dy()), uint32(0)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := n.Pix[n.PixOffset(b.Min.X, y):]
		for x := range b.Dx() {
			r, g, bl, a := uint32(row[4*x]), uint32(row[4*x+1]), uint32(row[4*x+2]), uint32(row[4*x+3])
			if a != 255 {
				clear = 1
			}
			// Red and blue without the green, one of the transforms of the format.
			pix = append(pix, a<<24|(r-g)&255<<16|g<<8|(bl-g)&255)
		}
	}
	file := func(guessed bool) []byte {
		var o bitWriter
		o.put(0x2f, 8)
		o.put(uint32(b.Dx()-1), 14)
		o.put(uint32(b.Dy()-1), 14)
		o.put(clear, 1)
		o.put(0, 3)
		o.put(1|2<<1, 3) // without the green
		p, depth := pix, 1
		if !fast {
			depth = 48
		}
		if guessed {
			const side = 9 // of the squares with a way to guess of their own: 2 to this
			o.put(1|0<<1, 3)
			o.put(side-2, 3)
			ways := make([]uint32, ((b.Dx()-1)>>side+1)*((b.Dy()-1)>>side+1))
			for i := range ways {
				ways[i] = 255<<24 | 11<<8
			}
			o.picture(ways, (b.Dx()-1)>>side+1, 1, false)
			p = unguessed(pix, b.Dx())
		}
		o.put(0, 1) // no more transforms
		o.picture(p, b.Dx(), depth, true)
		return o.end()
	}
	data := file(false)
	if !fast {
		if other := file(true); len(other) < len(data) {
			data = other
		}
	}
	odd := len(data) & 1
	head := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8L"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(head[4:], uint32(12+len(data)+odd))
	binary.LittleEndian.PutUint32(head[16:], uint32(len(data)))
	_, err := w.Write(append(append(head, data...), make([]byte, odd)...))
	return err
}

// unguessed is pix less what the format's way 11 guesses of each pixel: the one on the
// left or the one above, whichever is closer to both and their corner.
func unguessed(pix []uint32, w int) []uint32 {
	to := make([]uint32, len(pix))
	for i, p := range pix {
		guess := uint32(255 << 24)
		switch {
		case i == 0:
		case i < w:
			guess = pix[i-1]
		case i%w == 0:
			guess = pix[i-w]
		default:
			l, t, c := pix[i-1], pix[i-w], pix[i-w-1]
			if guess = t; apart(t, c) < apart(l, c) {
				guess = l
			}
		}
		to[i] = less(p, guess)
	}
	return to
}

// less is a-b for each of the four bytes.
func less(a, b uint32) uint32 {
	return ((a|0x00ff00ff)-(b&0xff00ff00))&0xff00ff00 | ((a|0xff00ff00)-(b&0x00ff00ff))&0x00ff00ff
}

func apart(a, b uint32) (sum int) {
	for s := 0; s < 32; s += 8 {
		d := int(a>>s&255) - int(b>>s&255)
		sum += max(d, -d)
	}
	return sum
}

// bitWriter writes bits, the lowest first.
type bitWriter struct {
	b   []byte
	acc uint64
	n   int
}

func (o *bitWriter) put(v uint32, n int) {
	o.acc |= uint64(v) << o.n
	for o.n += n; o.n >= 8; o.n -= 8 {
		o.b = append(o.b, byte(o.acc))
		o.acc >>= 8
	}
}

func (o *bitWriter) end() []byte {
	if o.n > 0 {
		o.put(0, 8-o.n)
	}
	return o.b
}

// step is a pixel, or as many as length from distance pixels before.
type step struct {
	pixel            uint32
	length, distance int
}

const (
	longest   = 4096
	farthest  = 1<<20 - 120
	hashBits  = 16
	greens    = 256 + 24
	distances = 40
)

// steps finds what repeats in pix, looking at as many places as depth for each.
func steps(pix []uint32, depth int) (l []step) {
	hash := func(i int) uint32 { return (pix[i]*0x9e3779b1 ^ pix[i+1]*0x85ebca6b) * 0xc2b2ae35 >> (32 - hashBits) }
	last := make([]int32, 1<<hashBits)
	before := make([]int32, len(pix))
	note := func(i int) {
		if i+1 < len(pix) {
			h := hash(i)
			before[i], last[h] = last[h], int32(i+1) // from 1: 0 is none
		}
	}
	find := func(i int) (length, distance int) {
		if i+3 > len(pix) {
			return 0, 0
		}
		most := min(longest, len(pix)-i)
		at := int(last[hash(i)]) - 1
		for tries := depth; at >= 0 && i-at <= farthest && tries > 0; tries-- {
			if length == 0 || length < most && pix[at+length] == pix[i+length] {
				n := 0
				for n < most && pix[at+n] == pix[i+n] {
					n++
				}
				if n > length {
					length, distance = n, i-at
				}
				if n == most {
					break
				}
			}
			at = int(before[at]) - 1
		}
		return length, distance
	}
	for i := 0; i < len(pix); {
		n, d := find(i)
		if n < 3 {
			l = append(l, step{pixel: pix[i]})
			note(i)
			i++
			continue
		}
		l = append(l, step{length: n, distance: d})
		for range n {
			note(i)
			i++
		}
	}
	return l
}

// parted is the format's code for v, with the bits that say the rest.
func parted(v int) (code int, rest uint32, n int) {
	if v--; v < 4 {
		return v, 0, 0
	}
	high := bits.Len(uint(v)) - 1
	return 2*high + v>>(high-1)&1, uint32(v & (1<<(high-1) - 1)), high - 1
}

// place is the format's number for a distance: the pixels above and on the left have some
// of their own.
func place(distance, w int) int {
	switch distance {
	case w:
		return 1
	case 1:
		return 2
	case w + 1:
		return 3
	case w - 1:
		return 4
	}
	return distance + 120
}

// picture writes pix, in rows of w. whole says that it is the picture itself.
func (o *bitWriter) picture(pix []uint32, w, depth int, whole bool) {
	l := steps(pix, depth)
	green, red, blue, alpha, far := make([]int, greens), make([]int, 256), make([]int, 256), make([]int, 256), make([]int, distances)
	for _, s := range l {
		if s.length > 0 {
			code, _, _ := parted(s.length)
			green[256+code]++
			code, _, _ = parted(place(s.distance, w))
			far[code]++
			continue
		}
		green[s.pixel>>8&255]++
		red[s.pixel>>16&255]++
		blue[s.pixel&255]++
		alpha[s.pixel>>24]++
	}
	o.put(0, 1) // no colors are kept
	if whole {
		o.put(0, 1) // one set of codes for all of it
	}
	g, r, b, a, f := o.codes(green), o.codes(red), o.codes(blue), o.codes(alpha), o.codes(far)
	for _, s := range l {
		if s.length > 0 {
			code, rest, n := parted(s.length)
			g.put(o, 256+code)
			o.put(rest, n)
			code, rest, n = parted(place(s.distance, w))
			f.put(o, code)
			o.put(rest, n)
			continue
		}
		g.put(o, int(s.pixel>>8&255))
		r.put(o, int(s.pixel>>16&255))
		b.put(o, int(s.pixel&255))
		a.put(o, int(s.pixel>>24))
	}
}

// prefixes are the bits for each symbol, and how many.
type prefixes struct {
	bits []uint32
	len  []int
}

func (p prefixes) put(o *bitWriter, symbol int) { o.put(p.bits[symbol], p.len[symbol]) }

// codes makes a prefix code for symbols that come as often as count says, and writes it.
func (o *bitWriter) codes(count []int) prefixes {
	var used []int
	for i, n := range count {
		if n > 0 {
			used = append(used, i)
		}
	}
	if len(used) == 0 {
		used = []int{0}
	}
	if len(used) <= 2 && used[len(used)-1] < 256 {
		p := prefixes{make([]uint32, len(count)), make([]int, len(count))}
		o.put(1, 1)
		o.put(uint32(len(used)-1), 1)
		o.put(1, 1) // the first has 8 bits, too
		for i, s := range used {
			if o.put(uint32(s), 8); len(used) == 2 {
				p.bits[s], p.len[s] = uint32(i), 1
			}
		}
		return p
	}
	o.put(0, 1)
	p := lengths(count, 15)
	// The lengths have a code of their own, with 16 to 18 for some that repeat.
	type part struct{ code, rest, n int }
	var parts []part
	for i := 0; i < len(p.len); {
		n := 1
		for i+n < len(p.len) && p.len[i+n] == p.len[i] {
			n++
		}
		switch v := p.len[i]; {
		case v == 0 && n >= 11:
			n = min(n, 138)
			parts = append(parts, part{18, n - 11, 7})
		case v == 0 && n >= 3:
			parts = append(parts, part{17, n - 3, 3})
		case v != 0 && n >= 4:
			n = min(n, 7)
			parts = append(parts, part{v, 0, 0}, part{16, n - 4, 2})
		default:
			n = 1
			parts = append(parts, part{v, 0, 0})
		}
		i += n
	}
	often := make([]int, 19)
	for _, q := range parts {
		often[q.code]++
	}
	inner := lengths(often, 7)
	order := []int{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	n := len(order)
	for n > 4 && inner.len[order[n-1]] == 0 {
		n--
	}
	o.put(uint32(n-4), 4)
	for _, s := range order[:n] {
		o.put(uint32(inner.len[s]), 3)
	}
	o.put(0, 1) // the lengths of all symbols follow
	if slices.Max(often) == len(parts) {
		inner.len = make([]int, 19) // the only one takes no bits
	}
	for _, q := range parts {
		inner.put(o, q.code)
		o.put(uint32(q.rest), q.n)
	}
	return p
}

// lengths makes a Huffman code with no more bits than most for a symbol.
func lengths(count []int, most int) prefixes {
	type node struct{ n, symbol, a, b int }
	p := prefixes{make([]uint32, len(count)), make([]int, len(count))}
	for least := 1; ; least *= 2 {
		var all []node
		for i, n := range count {
			if n > 0 {
				all = append(all, node{max(n, least), i, -1, -1})
			}
		}
		if len(all) == 1 {
			p.len[all[0].symbol] = 1
			break
		}
		slices.SortStableFunc(all, func(a, b node) int { return cmp.Compare(a.n, b.n) })
		leaves, i, j := len(all), 0, len(all)
		next := func() (k int) {
			if i < leaves && (j >= len(all) || all[i].n <= all[j].n) {
				i++
				return i - 1
			}
			j++
			return j - 1
		}
		for range leaves - 1 {
			a := next()
			b := next()
			all = append(all, node{all[a].n + all[b].n, -1, a, b})
		}
		deep := make([]int, len(all))
		longest := 0
		for k := len(all) - 1; k >= 0; k-- {
			if m := all[k]; m.symbol < 0 {
				deep[m.a], deep[m.b] = deep[k]+1, deep[k]+1
			} else {
				p.len[m.symbol] = deep[k]
				longest = max(longest, deep[k])
			}
		}
		if longest <= most {
			break
		}
	}
	code := uint32(0)
	for n := 1; n <= most; n++ {
		for s, l := range p.len {
			if l == n {
				p.bits[s] = bits.Reverse32(code) >> (32 - n)
				code++
			}
		}
		code <<= 1
	}
	return p
}
