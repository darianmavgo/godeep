package paint

import "image"

// Sliding is the memory of a picture that scrolls. It has room beyond the
// picture, so most often that moves by beginning at another row of it, and no
// pixels are copied.
type Sliding struct {
	pix []uint8
	at  int // where the picture begins
}

// New is a picture of this size in s.
func (s *Sliding) New(size image.Point) *image.NRGBA {
	n := 4 * size.X * size.Y
	s.pix, s.at = make([]uint8, n+4*size.X*(size.Y/2)), 0
	return &image.NRGBA{Pix: s.pix[:n:n], Stride: 4 * size.X, Rect: image.Rectangle{Max: size}}
}

// move makes row by of img, which is in s, its first. by is less than 0 if it
// gets rows above. What the rows show that weren't in it isn't defined.
func (s *Sliding) move(img *image.NRGBA, by int) {
	n := len(img.Pix)
	to := s.at + by*img.Stride
	if to < 0 || to+n > len(s.pix) {
		// Go on from the end with the most room.
		was := to
		if to = 0; by < 0 {
			to = (len(s.pix) - n) / img.Stride * img.Stride
		}
		lo, hi := max(was, s.at), min(was, s.at)+n // what stays in it
		copy(s.pix[to+lo-was:], s.pix[lo:hi])
	}
	s.at = to
	img.Pix = s.pix[to : to+n : to+n]
}
