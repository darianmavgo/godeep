package wm

import (
	"context"
	"image"
	"image/color"
	"math"
	"strings"

	"godeep/kernel/gpu"
)

// Pointer is a shape of the mouse pointer.
type Pointer uint8

const (
	PointerArrow Pointer = iota
	PointerNone          // not shown, as over a film
	PointerText
	PointerHand
	PointerGrab
	PointerGrabbing
	PointerCross
	PointerMove
	PointerEW // to pull an edge left and right
	PointerNS
	PointerNWSE
	PointerNESW
	PointerNo
	PointerWait
)

// shape is a pointer's picture: '#' is black, '.' is white. The point that it
// points at is hot.
type shape struct {
	rows []string
	hot  image.Point
}

var arrow = []string{
	"#",
	"##",
	"#.#",
	"#..#",
	"#...#",
	"#....#",
	"#.....#",
	"#......#",
	"#.......#",
	"#........#",
	"#.....#####",
	"#..#..#",
	"#.# #..#",
	"##  #..#",
	"#    #..#",
	"     ####",
}

var shapes = [...]shape{
	PointerArrow: {arrow, image.Point{}},
	PointerNone:  {[]string{" "}, image.Point{}},
	PointerText: outlined(3, 7,
		"### ###",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"   #   ",
		"### ###"),
	PointerHand: {[]string{
		"    ##       ",
		"   #..#      ",
		"   #..#      ",
		"   #..#      ",
		"   #..###    ",
		"   #..#..##  ",
		"   #..#..#.# ",
		"## #..#..#..#",
		"#..#........#",
		"#...........#",
		" #..........#",
		" #..........#",
		"  #........# ",
		"  #........# ",
		"   #......#  ",
		"   ########  ",
	}, image.Pt(4, 1)},
	PointerGrab: {[]string{
		"      ##      ",
		"   ###..###   ",
		"  #..#..#..#  ",
		"  #..#..#..## ",
		"  #..#..#..#.#",
		"  #..#..#..#.#",
		"## #.........#",
		"#..#.........#",
		"#............#",
		" #...........#",
		"  #..........#",
		"  #.........# ",
		"   #........# ",
		"    #......#  ",
		"    ########  ",
	}, image.Pt(7, 7)},
	PointerGrabbing: {[]string{
		"   ## ## ##   ",
		"  #..#..#..## ",
		"  #..#..#..#.#",
		"  #..........#",
		" ##..........#",
		"#............#",
		"#............#",
		" #...........#",
		"  #.........# ",
		"   #........# ",
		"    #......#  ",
		"    ########  ",
	}, image.Pt(7, 5)},
	PointerCross: drawn(func(x, y int) bool { return x == 0 || y == 0 }),
	PointerMove:  drawn(func(x, y int) bool { return pull(x, y) || pull(y, x) }),
	PointerEW:    drawn(pull),
	PointerNS:    drawn(func(x, y int) bool { return pull(y, x) }),
	PointerNWSE:  drawn(slant),
	PointerNESW:  drawn(func(x, y int) bool { return slant(-x, y) }),
	PointerNo: drawn(func(x, y int) bool {
		r := math.Hypot(float64(x), float64(y))
		return r >= 5.2 && r < 7.4 || r < 6 && (x == y || x == y+1)
	}),
	PointerWait: {[]string{
		"###########",
		"#.........#",
		" ######### ",
		"  #.....#  ",
		"  #.....#  ",
		"  ##.#.##  ",
		"   ##.##   ",
		"    #.#    ",
		"   #.#.#   ",
		"  #..#..#  ",
		"  #.###.#  ",
		"  #######  ",
		" ######### ",
		"#.........#",
		"###########",
	}, image.Pt(5, 7)},
}

// pull is an arrow both ways along x, 7 long from the middle.
func pull(x, y int) bool {
	x, y = max(x, -x), max(y, -y)
	return x <= 7 && (y == 0 || y <= 3 && x <= 7-y && x >= 4)
}

// slant is an arrow from the top left to the bottom right.
func slant(x, y int) bool {
	if x+y > 0 {
		x, y = -x, -y
	}
	return x >= -5 && y >= -5 && x <= 5 && y <= 5 && (x == y || x+y <= -6)
}

// drawn is the shape of the pixels that black says are, around what it points
// at.
func drawn(black func(x, y int) bool) shape {
	const r = 7
	var rows []string
	for y := -r; y <= r; y++ {
		row := []byte(strings.Repeat(" ", 2*r+1))
		for x := -r; x <= r; x++ {
			if black(x, y) {
				row[x+r] = '#'
			}
		}
		rows = append(rows, string(row))
	}
	return outlined(r, r, rows...)
}

// outlined is a black shape that points at (x, y) with a white line around it,
// to be seen on black.
func outlined(x, y int, rows ...string) shape {
	at := func(x, y int) bool { return y >= 0 && y < len(rows) && x >= 0 && x < len(rows[y]) && rows[y][x] == '#' }
	out := shape{hot: image.Pt(x+1, y+1)}
	for y := -1; y <= len(rows); y++ {
		row := []byte(strings.Repeat(" ", len(rows[0])+2))
		for x := range row {
			if at(x-1, y) {
				row[x] = '#'
				continue
			}
			for i := range 9 {
				if at(x-1+i%3-1, y+i/3-1) {
					row[x] = '.'
				}
			}
		}
		out.rows = append(out.rows, string(row))
	}
	return out
}

// each calls f with every pixel of the shape that isn't clear.
func (s *shape) each(f func(x, y int, white bool)) {
	for y, row := range s.rows {
		for x, ch := range row {
			if ch != ' ' {
				f(x, y, ch == '.')
			}
		}
	}
}

// rect is what the shape covers when it points at p.
func (s *shape) rect(p image.Point, scale int) image.Rectangle {
	w := 0
	for _, row := range s.rows {
		w = max(w, len(row))
	}
	p = p.Sub(s.hot.Mul(scale))
	return image.Rectangle{Min: p, Max: p.Add(image.Pt(w, len(s.rows)).Mul(scale))}
}

// image is the shape for a hardware pointer.
func (s *shape) image(scale int) *image.NRGBA {
	img := image.NewNRGBA(s.rect(s.hot.Mul(scale), scale))
	s.each(func(px, py int, white bool) {
		c := color.NRGBA{A: 0xff}
		if white {
			c = color.NRGBA{0xff, 0xff, 0xff, 0xff}
		}
		for y := range scale {
			for x := range scale {
				img.SetNRGBA(px*scale+x, py*scale+y, c)
			}
		}
	})
	return img
}

// SetPointer is the shape of the mouse pointer while it is over the window's
// content.
func (w *Window) SetPointer(ctx context.Context, p Pointer) error {
	if int(p) >= len(shapes) {
		p = PointerArrow
	}
	return w.m.do(ctx, func() { w.pointer = p }) // flush shows it
}

// pointerNow is the shape that the pointer should have: the window's under it,
// but the arrow over all that is the desktop's own, and while something is
// moved.
func (m *Manager) pointerNow() Pointer {
	if m.pick.on || m.over.on || m.dnd.on || m.drag != nil || m.sizing.win != nil || m.gapDrag.on || m.overlayTitle != "" || m.barHit(m.ptr) {
		return PointerArrow
	}
	if w := m.under(m.ptr); w != nil && w.pointer != PointerArrow && !w.closed && m.ptr.In(w.content()) {
		return w.pointer
	}
	return PointerArrow
}

// shapePointer changes the pointer's shape if it should have another one.
func (m *Manager) shapePointer() {
	want := m.pointerNow()
	if want == m.shape {
		return
	}
	m.shape = want
	if !m.hwShown {
		m.ptrDirty = true
		return
	}
	if m.setHardware(want, m.ptr) {
		return
	}
	// The display doesn't take it. Drawing it needs the old one gone.
	_ = m.hwCursor.SetCursor(m.ctx, nil, image.Point{}, image.Point{})
	m.hwCursor, m.hwShown, m.ptrDirty = nil, false, true
}

// setHardware gives the hardware pointer a shape, or else the arrow.
func (m *Manager) setHardware(p Pointer, at image.Point) bool {
	s, scale := &shapes[p], m.th.Scale
	if m.hwCursor.SetCursor(m.ctx, s.image(scale), s.hot.Mul(scale), at) == nil {
		return true
	}
	return p != PointerArrow && m.hwCursor.SetCursor(m.ctx, shapes[PointerArrow].image(scale), image.Point{}, at) == nil
}

func (m *Manager) pointerRect(p image.Point) image.Rectangle {
	return shapes[m.shape].rect(p, m.th.Scale)
}

func (m *Manager) drawPointer(clip image.Rectangle) {
	s := m.th.Scale
	at := m.pointerRect(m.ptr).Min
	shapes[m.shape].each(func(x, y int, white bool) {
		c := color.RGBA{A: 0xff}
		if white {
			c = color.RGBA{0xff, 0xff, 0xff, 0xff}
		}
		q := at.Add(image.Pt(x*s, y*s))
		gpu.Fill(m.screen, image.Rect(q.X, q.Y, q.X+s, q.Y+s).Intersect(clip), c)
	})
}
