package pic

import (
	"bytes"
	"encoding/binary"
	"image"
	"time"

	"golang.org/x/image/webp"
)

// riff calls f with the chunks in b.
func riff(b []byte, f func(name string, data []byte) bool) {
	for len(b) >= 8 {
		n := int(binary.LittleEndian.Uint32(b[4:]))
		if n < 0 || n > len(b)-8 {
			return // it is cut off
		}
		if !f(string(b[:4]), b[8:8+n]) {
			return
		}
		b = b[min(len(b), 8+n+n&1):]
	}
}

func riffChunk(to []byte, name string, data []byte) []byte {
	to = binary.LittleEndian.AppendUint32(append(to, name...), uint32(len(data)))
	if to = append(to, data...); len(data)&1 != 0 {
		to = append(to, 0)
	}
	return to
}

// movingWebP finds the pictures of an animated WebP. Each has the chunks of a
// file with one picture.
func movingWebP(b []byte) *Moving {
	three := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	m := &Moving{}
	moves, known := false, false
	riff(b[12:], func(name string, d []byte) bool {
		switch name {
		case "VP8X":
			if len(d) < 10 {
				return false
			}
			moves = d[0]&2 != 0
			m.Size = image.Pt(three(d[4:])+1, three(d[7:])+1)
			return moves && fits(m.Size)
		case "ANIM":
			if len(d) < 6 {
				return false
			}
			known = true
			if m.Repeat = int(binary.LittleEndian.Uint16(d[4:])) - 1; m.Repeat < 0 {
				m.Repeat = Forever
			}
		case "ANMF":
			if len(d) < 16 || !known {
				return false
			}
			at := image.Rect(0, 0, three(d[6:])+1, three(d[9:])+1).Add(image.Pt(2*three(d), 2*three(d[3:])))
			if !at.In(image.Rectangle{Max: m.Size}) {
				return false
			}
			p := part{at: at, over: d[15]&2 == 0, drop: d[15] & 1}
			data := d[16:]
			p.decode = func() (image.Image, error) { return webpPart(data, at.Size()) }
			return m.add(p, time.Duration(three(d[12:]))*time.Millisecond)
		}
		return true
	})
	if !moves {
		return nil
	}
	return m
}

func webpPart(data []byte, size image.Point) (image.Image, error) {
	var clear, colors []byte
	lossless := false
	riff(data, func(name string, d []byte) bool {
		switch name {
		case "ALPH":
			clear = d
		case "VP8 ", "VP8L":
			colors, lossless = d, name == "VP8L"
			return false
		}
		return true
	})
	if colors == nil {
		return nil, errMoving
	}
	body := []byte("WEBP")
	if lossless {
		body = riffChunk(body, "VP8L", colors)
	} else {
		if clear != nil {
			head := make([]byte, 10)
			head[0] = 1 << 4
			w, h := size.X-1, size.Y-1
			head[4], head[5], head[6] = byte(w), byte(w>>8), byte(w>>16)
			head[7], head[8], head[9] = byte(h), byte(h>>8), byte(h>>16)
			body = riffChunk(riffChunk(body, "VP8X", head), "ALPH", clear)
		}
		body = riffChunk(body, "VP8 ", colors)
	}
	img, err := webp.Decode(bytes.NewReader(riffChunk(nil, "RIFF", body)))
	if err != nil {
		return nil, err
	}
	if img.Bounds().Size() != size {
		return nil, errMoving
	}
	widen(img)
	return img, nil
}
