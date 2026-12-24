package kernel

import (
	"encoding/binary"
	"image"
)

// shrinkFrame is a screen of B, G, R, X bytes at most wide pixels across. Each
// pixel is the mean of all that it stands for: with some left out, one stroke
// of a letter looks twice as thick as the next. That may be up to 4096 pixels.
func shrinkFrame(pix []byte, stride int, size image.Point, wide int) *image.RGBA {
	w, h := size.X, size.Y
	if w > wide {
		w, h = wide, max(1, size.Y*wide/size.X)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	ends := make([]int, w) // where the pixels of each column end, in bytes
	most := 0
	for x := range ends {
		ends[x] = (x + 1) * size.X / w * 4
		most = max(most, (x+1)*size.X/w-x*size.X/w)
	}
	part := make([]uint64, most*(size.Y/h+1)+1) // 1/n
	for n := 1; n < len(part); n++ {
		part[n] = uint64(1<<32+n-1) / uint64(n)
	}
	const byte1 = 1<<8 - 1
	const each = 1<<20 - 1 // the three colors of a sum are 20 bits apart
	sums := make([]uint64, w)
	for y := range h {
		y0, y1 := y*size.Y/h, (y+1)*size.Y/h
		clear(sums)
		for sy := y0; sy < y1; sy++ {
			row := pix[sy*stride:][:size.X*4]
			at := 0
			for x, end := range ends {
				sum := sums[x]
				for ; at < end; at += 4 {
					p := uint64(binary.LittleEndian.Uint32(row[at:]))
					sum += p&byte1 | p&(byte1<<8)<<12 | p&(byte1<<16)<<24
				}
				sums[x] = sum
			}
		}
		out := img.Pix[y*img.Stride:][:w*4]
		from := 0
		for x, end := range ends {
			n := (end - from) / 4 * (y1 - y0)
			from = end
			by, half, sum := part[n], uint64(n/2), sums[x]
			o := out[x*4 : x*4+4 : x*4+4]
			o[0] = uint8((sum>>40 + half) * by >> 32)
			o[1] = uint8((sum>>20&each + half) * by >> 32)
			o[2] = uint8((sum&each + half) * by >> 32)
			o[3] = 0xff
		}
	}
	return img
}
