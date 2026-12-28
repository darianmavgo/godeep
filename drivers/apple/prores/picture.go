package prores

import "github.com/darianmavgo/puremedia/prores"

// store lays im out in mem as the engine reads it: 16-bit samples, the 10
// bits at the top, Cb and Cr interleaved.
func (p *picture) store(mem []byte, im *prores.Image) {
	row := make([]byte, p.chromaStride())
	for y := 0; y < p.h; y++ {
		for x, v := range im.Y[y*p.w : (y+1)*p.w] {
			le.PutUint16(row[2*x:], v<<6)
		}
		copy(mem[y*p.stride:], row[:2*p.w])
		cb, cr := im.Cb[y*im.ChromaWidth:(y+1)*im.ChromaWidth], im.Cr[y*im.ChromaWidth:(y+1)*im.ChromaWidth]
		for x := range cb {
			le.PutUint16(row[4*x:], cb[x]<<6)
			le.PutUint16(row[4*x+2:], cr[x]<<6)
		}
		copy(mem[p.rows*p.stride+y*p.chromaStride():], row[:4*len(cb)])
	}
}

// load reads a picture the engine wrote, rounded to 10 bits.
func (p *picture) load(mem []byte) *prores.Image {
	im := &prores.Image{ChromaWidth: p.w / 2}
	if p.is444 {
		im.ChromaWidth = p.w
	}
	im.Width, im.Height, im.Is444 = p.w, p.h, p.is444
	n := im.ChromaWidth * p.h
	im.Y, im.Cb, im.Cr = make([]uint16, p.w*p.h), make([]uint16, n), make([]uint16, n)
	ten := func(b []byte) uint16 { return uint16(min((uint32(le.Uint16(b))+32)>>6, 1023)) }
	row := make([]byte, p.chromaStride())
	for y := 0; y < p.h; y++ {
		copy(row, mem[y*p.stride:][:2*p.w])
		for x := 0; x < p.w; x++ {
			im.Y[y*p.w+x] = ten(row[2*x:])
		}
		copy(row, mem[p.rows*p.stride+y*p.chromaStride():][:4*im.ChromaWidth])
		for x := 0; x < im.ChromaWidth; x++ {
			im.Cb[y*im.ChromaWidth+x], im.Cr[y*im.ChromaWidth+x] = ten(row[4*x:]), ten(row[4*x+2:])
		}
	}
	return im
}
