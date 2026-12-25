package sh

import "image"

// dragged reports whether the pointer has gone far enough from where it was
// pressed to select text. A click that shakes a little must not: what it marks
// would be copied, over what was copied elsewhere to be pasted here.
func dragged(from, to image.Point, scale int) bool {
	d, far := to.Sub(from), 6*max(1, scale)
	return d.X*d.X+d.Y*d.Y >= far*far
}
