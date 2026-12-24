package pic

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"time"
)

const pngStart = "\x89PNG\r\n\x1a\n"

func pngChunk(to []byte, name string, data ...[]byte) []byte {
	n := 0
	for _, d := range data {
		n += len(d)
	}
	to = binary.BigEndian.AppendUint32(to, uint32(n))
	from := len(to)
	to = append(to, name...)
	for _, d := range data {
		to = append(to, d...)
	}
	return binary.BigEndian.AppendUint32(to, crc32.ChecksumIEEE(to[from:]))
}

// movingPNG finds the pictures of an animated PNG. Each is made a PNG file of
// its own, with what the file says of all before its first picture.
func movingPNG(b []byte) *Moving {
	word := binary.BigEndian.Uint32
	m := &Moving{}
	var head, common []byte
	var data [][]byte // of the picture that cur is for
	var cur part
	var delay time.Duration
	open, moves, begun := false, false, false
	end := func() {
		if !open || len(data) == 0 {
			return
		}
		p, head, common, data := cur, head, common, data
		p.decode = func() (image.Image, error) {
			own := bytes.Clone(head)
			binary.BigEndian.PutUint32(own, uint32(p.at.Dx()))
			binary.BigEndian.PutUint32(own[4:], uint32(p.at.Dy()))
			file := pngChunk([]byte(pngStart), "IHDR", own)
			file = pngChunk(append(file, common...), "IDAT", data...)
			return png.Decode(bytes.NewReader(pngChunk(file, "IEND")))
		}
		m.add(p, delay)
	}
	for b = b[len(pngStart):]; len(b) >= 12; {
		n := int(word(b))
		if n < 0 || n > len(b)-12 {
			break
		}
		name, d, all := string(b[4:8]), b[8:8+n], b[:12+n]
		b = b[12+n:]
		switch name {
		case "IHDR":
			if n != 13 || head != nil {
				return nil
			}
			head = d
			m.Size = image.Pt(int(word(d)), int(word(d[4:])))
			if !fits(m.Size) {
				return nil
			}
		case "acTL":
			if n != 8 || begun {
				continue
			}
			moves = true
			switch plays := int(word(d[4:])); plays {
			case 0:
				m.Repeat = Forever
			default:
				m.Repeat = plays - 1
			}
		case "fcTL":
			if n != 26 || head == nil {
				return m.whole(moves)
			}
			end()
			data = nil
			at := image.Rect(0, 0, int(word(d[4:])), int(word(d[8:]))).Add(image.Pt(int(word(d[12:])), int(word(d[16:]))))
			if at.Empty() || !at.In(image.Rectangle{Max: m.Size}) {
				open = false
				return m.whole(moves)
			}
			cur = part{at: at, over: d[25] == 1, drop: min(d[24], dropBack)}
			if len(m.parts) == 0 && cur.drop == dropBack {
				cur.drop = dropClear
			}
			per := time.Duration(binary.BigEndian.Uint16(d[22:]))
			if per == 0 {
				per = 100
			}
			delay = (time.Duration(binary.BigEndian.Uint16(d[20:])) * time.Second / per).Truncate(time.Millisecond)
			open = true
		case "IDAT":
			begun = true
			if open {
				data = append(data, d)
			}
		case "fdAT":
			if open && n > 4 {
				data = append(data, d[4:])
			}
		case "IEND":
			b = nil
		default:
			if !begun && name != "iCCP" && name != "eXIf" {
				common = append(common, all...)
			}
		}
	}
	end()
	return m.whole(moves)
}

// whole is m if the file said that it moves.
func (m *Moving) whole(moves bool) *Moving {
	if !moves {
		return nil
	}
	return m
}
