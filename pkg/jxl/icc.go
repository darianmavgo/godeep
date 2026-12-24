package jxl

import "encoding/binary"

// readICC reads a colour profile. It is stored as commands that rebuild it from
// what profiles usually hold.
func readICC(b *bitReader) []byte {
	n := b.u64()
	check(n <= 1<<24, "the colour profile is too large")
	c := readCodes(b, 41, true)
	r := newReader(c, b, 0)
	var data []byte
	var p1, p2 byte
	for i := range int(n) {
		ctx := 0
		if i > 128 {
			ctx = 1 + iccKind1(p1) + 8*iccKind2(p2)
		}
		v := r.read(b, ctx)
		b.done()
		check(v < 256, "the colour profile is broken")
		data = append(data, byte(v))
		p1, p2 = byte(v), p1
	}
	r.end(b)
	return unpackICC(data)
}

func iccLetter(b byte) bool { return b|32 >= 'a' && b|32 <= 'z' }
func iccDigit(b byte) bool  { return b >= '0' && b <= '9' || b == '.' || b == ',' }

func iccKind1(b byte) int {
	switch {
	case iccLetter(b):
		return 0
	case iccDigit(b):
		return 1
	case b <= 1:
		return 2 + int(b)
	case b <= 15:
		return 4
	case b == 255:
		return 6
	case b > 240:
		return 5
	}
	return 7
}

func iccKind2(b byte) int {
	switch {
	case iccLetter(b):
		return 0
	case iccDigit(b):
		return 1
	case b <= 15:
		return 2
	case b > 240:
		return 3
	}
	return 4
}

// iccStream takes bytes from the front.
type iccStream []byte

func (s *iccStream) take(n int) []byte {
	check(n >= 0 && n <= len(*s), "the colour profile is broken")
	v := (*s)[:n]
	*s = (*s)[n:]
	return v
}

func (s *iccStream) varint() int {
	v := uint64(0)
	for shift := 0; shift < 63; shift += 7 {
		c := s.take(1)[0]
		v |= uint64(c&127) << shift
		if c < 128 {
			break
		}
	}
	check(v < 1<<32, "the colour profile is broken")
	return int(v)
}

var iccTags = [...]string{
	"rTRC", "rXYZ", "cprt", "wtpt", "bkpt", "rXYZ", "gXYZ", "bXYZ", "kXYZ", "rTRC",
	"gTRC", "bTRC", "kTRC", "chad", "desc", "chrm", "dmnd", "dmdd", "lumi",
}

var iccData = [...]string{"XYZ ", "desc", "text", "mluc", "para", "curv", "sf32", "gbd "}

func unpackICC(all []byte) []byte {
	s := iccStream(all)
	size := s.varint()
	n := s.varint()
	check(size <= 1<<28 && size+65536 >= len(all), "the colour profile is too large")
	cmd := iccStream(s.take(n))
	head := s.take(min(size, 128))
	out := make([]byte, 0, min(size, 1<<20))
	for i, v := range head {
		p := byte(0)
		switch {
		case i < 4:
			p = byte(size >> (24 - 8*i))
		case i == 8:
			p = 4
		case i >= 12 && i < 24:
			p = "mntrRGB XYZ "[i-12]
		case i >= 36 && i < 40:
			p = "acsp"[i-36]
		case i >= 41 && i < 44:
			switch {
			case out[40] == 'A':
				p = "APPL"[i-40]
			case out[40] == 'M':
				p = "MSFT"[i-40]
			case i > 41 && out[40] == 'S' && out[41] == 'G':
				p = "SGI "[i-40]
			case i > 41 && out[40] == 'S' && out[41] == 'U':
				p = "SUNW"[i-40]
			}
		case i == 70:
			p = 246
		case i == 71:
			p = 214
		case i == 73:
			p = 1
		case i == 78:
			p = 211
		case i == 79:
			p = 45
		case i >= 80 && i < 84:
			p = out[4+i-80]
		}
		out = append(out, p+v)
	}
	if size <= 128 {
		check(len(s) == 0, "the colour profile is broken")
		return out
	}
	add := func(v ...byte) {
		check(len(out)+len(v) <= size, "the colour profile is broken")
		out = append(out, v...)
	}
	if tags := cmd.varint() - 1; tags >= 0 {
		check(tags <= (size-128)/12, "the colour profile is broken")
		add(binary.BigEndian.AppendUint32(nil, uint32(tags))...)
		start, length := 128+tags*12, 0
		for len(cmd) > 0 {
			c := cmd.take(1)[0]
			code := int(c & 63)
			if code == 0 {
				break
			}
			check(code <= 20, "the colour profile is broken")
			var tag string
			if code == 1 {
				tag = string(s.take(4))
			} else {
				tag = iccTags[code-2]
			}
			if c&64 == 0 {
				start += length
			} else {
				start = cmd.varint()
			}
			if c&128 != 0 {
				length = cmd.varint()
			} else {
				switch tag {
				case "rXYZ", "gXYZ", "bXYZ", "kXYZ", "wtpt", "bkpt", "lumi":
					length = 20
				}
			}
			check(start+length <= size, "the colour profile is broken")
			put := func(tag string, at int) {
				v := binary.BigEndian.AppendUint32([]byte(tag), uint32(at))
				add(binary.BigEndian.AppendUint32(v, uint32(length))...)
			}
			put(tag, start)
			switch code {
			case 2:
				put("gTRC", start)
				put("bTRC", start)
			case 3:
				put("gXYZ", start+length)
				put("bXYZ", start+2*length)
			}
		}
	}
	for len(cmd) > 0 {
		c := cmd.take(1)[0]
		switch {
		case c == 1:
			add(s.take(cmd.varint())...)
		case c == 2 || c == 3:
			add(iccShuffle(s.take(cmd.varint()), int(c-1)*2)...)
		case c == 4:
			flags := cmd.take(1)[0]
			width, order := int(flags&3)+1, int(flags>>2&3)
			check(width != 3 && order != 3, "the colour profile is broken")
			stride := width
			if flags&16 != 0 {
				stride = cmd.varint()
				check(stride >= width, "the colour profile is broken")
			}
			check(stride*4 < len(out), "the colour profile is broken")
			v := s.take(cmd.varint())
			if width > 1 {
				v = iccShuffle(v, width)
			}
			for i := 0; i < len(v); i += width {
				var prev [3]uint32
				for j := range order + 1 {
					at := len(out) - stride*(j+1)
					for _, x := range out[at : at+width] {
						prev[j] = prev[j]<<8 | uint32(x)
					}
				}
				p := prev[0]
				switch order {
				case 1:
					p = 2*prev[0] - prev[1]
				case 2:
					p = 3*(prev[0]-prev[1]) + prev[2]
				}
				for j := range min(width, len(v)-i) {
					add(v[i+j] + byte(p>>(8*(width-1-j))))
				}
			}
		case c == 10:
			add([]byte("XYZ \x00\x00\x00\x00")...)
			add(s.take(12)...)
		case c >= 16 && c <= 23:
			add([]byte(iccData[c-16] + "\x00\x00\x00\x00")...)
		default:
			fail("the colour profile is broken")
		}
	}
	check(len(out) == size && len(s) == 0, "the colour profile is broken")
	return out
}

// iccShuffle puts together numbers whose high bytes are stored first, then
// their lower ones.
func iccShuffle(v []byte, width int) []byte {
	out := make([]byte, 0, len(v))
	h := ceilDiv(len(v), width)
	for i := range h {
		at := i
		for j := range width {
			if len(out) == len(v) {
				break
			}
			out = append(out, v[at])
			// The last numbers may lack their lowest bytes.
			if rest := len(v) % width; rest == 0 || j < rest {
				at += h
			} else {
				at += h - 1
			}
		}
	}
	return out
}
