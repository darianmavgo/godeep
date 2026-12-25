package app

import "image"

// keepShape is r, a window that the user drags by an edge of it (WM_SIZING), with
// the shape of size inside of its frame. The opposite edge stays where it is.
func keepShape(edge uintptr, r image.Rectangle, frame, least, size image.Point) image.Rectangle {
	const (
		left = 1 + iota
		right
		top
		topLeft
		topRight
		bottom
		bottomLeft
	)
	ratio := float64(size.X) / float64(size.Y)
	in := r.Size().Sub(frame)
	if edge == top || edge == bottom {
		in.X = int(float64(in.Y)*ratio + 0.5)
	} else {
		in.Y = int(float64(in.X)/ratio + 0.5)
	}
	if in.X < least.X {
		in = image.Pt(least.X, int(float64(least.X)/ratio+0.5))
	}
	if in.Y < least.Y {
		in = image.Pt(int(float64(least.Y)*ratio+0.5), least.Y)
	}
	in = in.Add(frame)
	if edge == left || edge == topLeft || edge == bottomLeft {
		r.Min.X = r.Max.X - in.X
	} else {
		r.Max.X = r.Min.X + in.X
	}
	if edge == top || edge == topLeft || edge == topRight {
		r.Min.Y = r.Max.Y - in.Y
	} else {
		r.Max.Y = r.Min.Y + in.Y
	}
	return r
}
