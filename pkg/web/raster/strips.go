package skia

import (
	"godeep/kernel/gpu"
)

// severalCores is how many bytes of pixels are worth waking other cores for.
const severalCores = 1 << 20

// inStrips calls draw for the rows y0 to y1 in pieces, on several cores if
// there are that many bytes in them. draw must not panic nor call inStrips.
func inStrips(y0, y1, rowBytes int, draw func(y0, y1 int)) {
	h := y1 - y0
	if h*rowBytes < severalCores {
		draw(y0, y1)
		return
	}
	n := min(32, h)
	gpu.ParallelStrips(n, func(_, i int) { draw(y0+i*h/n, y0+(i+1)*h/n) })
}

// repeat fills row with its first pixel.
func repeat(row []byte) {
	for done := 4; done < len(row); done *= 2 {
		copy(row[done:], row[:done])
	}
}
