package paint

import (
	"image"
	"image/color"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// The sizes of the pictures that automatic dark mode looks at: icons, and thin ones that
// separate things. Others may be photos and stay as they are.
const (
	iconSide = 64
	thinSide = 8
)

// darkens says what automatic dark mode does to the picture img of n, which has the style
// st, where it takes w by h. nil: nothing. The colors of st itself are changed already.
func darkens(st *css.Style, n *dom.Node, img image.Image, w, h float64) func(image.Image) image.Image {
	if st == nil || !st.Darkened || img == nil {
		return nil
	}
	if _, ok := img.(framed); ok {
		return nil
	}
	icon := math.Ceil(w) <= iconSide && math.Ceil(h) <= iconSide
	if n != nil {
		switch n.Tag {
		case "canvas", "video":
			return nil
		case "svg": // its shapes have colors as text has
			if !icon {
				return nil
			}
			return func(img image.Image) image.Image {
				return recolored(img, func(c color.NRGBA) color.NRGBA { return css.Darken(c, css.RoleInk, color.NRGBA{}) })
			}
		}
	}
	size := img.Bounds().Size()
	if !icon && size.X > thinSide && size.Y > thinSide || !drawing(img) {
		return nil
	}
	return func(img image.Image) image.Image { return recolored(img, flipped) }
}

// recolored is img with the colors that by makes of its own.
func recolored(img image.Image, by func(color.NRGBA) color.NRGBA) image.Image {
	b := img.Bounds()
	out := image.NewNRGBA(b)
	known := map[color.NRGBA]color.NRGBA{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 0 {
				continue
			}
			to, ok := known[c]
			if !ok {
				to = by(c)
				known[c] = to
			}
			out.SetNRGBA(x, y, to)
		}
	}
	return out
}

// flipped is c with the opposite lightness of HSL, in linear light.
func flipped(c color.NRGBA) color.NRGBA {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	r, g, b := lin(c.R), lin(c.G), lin(c.B)
	// With the same hue and saturation, each part moves by what the middle of the
	// lightest and the darkest one moves, and what is between them stays as large
	// a part of what there is room for.
	by := 1 - max(r, g, b) - min(r, g, b)
	out := func(f float64) uint8 {
		if f = min(max(f+by, 0), 1); f <= 0.0031308 {
			f *= 12.92
		} else {
			f = 1.055*math.Pow(f, 1/2.4) - 0.055
		}
		return uint8(math.Round(f * 255))
	}
	return color.NRGBA{out(r), out(g), out(b), c.A}
}

// What Chromium looks at in a picture.
const (
	mostBlocks  = 10
	mostSamples = 1000
)

// drawing reports whether img looks like a drawing in few dark colors, going by some of its
// pixels, and not like a photo or something whose colors have a meaning.
func drawing(img image.Image) bool {
	if s, ok := img.(*skia.SVG); ok {
		img = s.NRGBA
	}
	r := img.Bounds()
	if r.Empty() {
		return false
	}
	w, h := r.Dx(), r.Dy()
	nx, ny := min(mostBlocks, w), min(mostBlocks, h)
	each := min(mostSamples, w*h) / (nx * ny)
	edge := func(k, n, size int) int { return int(math.Round(float64(float32(size) / float32(n) * float32(k)))) }
	var seen []color.NRGBA
	clear, full := 0, 0
	root := math.Sqrt(float64(each))
	for j := range ny {
		for i := range nx {
			x0, x1, y0, y1 := edge(i, nx, w), edge(i+1, nx, w), edge(j, ny, h), edge(j+1, ny, h)
			dx, dy := max(1, int(math.Ceil(float64(x1-x0)/root))), max(1, int(math.Ceil(float64(y1-y0)/root)))
			for y := y0; y < y1; y += dy {
				for x := x0; x < x1; x += dx {
					if c := color.NRGBAModel.Convert(img.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA); c.A < 128 {
						clear++
					} else {
						seen = append(seen, c)
					}
				}
			}
			if float64(len(seen)) > 0.2*float64(each) { // of all blocks so far, as Chromium counts
				full++
			}
		}
	}
	if len(seen) == 0 {
		return false
	}
	n := float64(len(seen))
	colored, light, vivid, tinted := 0, 0, 0, 0
	for _, c := range seen {
		R, G, B := int(c.R), int(c.G), int(c.B)
		if abs(R-G)+abs(G-B) > 8 {
			colored++
		}
		if (R*299+G*587+B*114)/1000 >= 96 {
			light++
		}
		chroma := max(R, G, B) - min(R, G, B)
		if chroma >= 80 {
			vivid++
		}
		if chroma >= 20 {
			tinted++
		}
	}
	inColor := colored > len(seen)/100
	kinds := map[int]bool{}
	for _, c := range seen {
		if inColor {
			kinds[int(c.R>>4)<<8|int(c.G>>4)<<4|int(c.B>>4)] = true
		} else {
			kinds[(int(c.R)*5+int(c.G)*3+int(c.B)*2)/10/16] = true
		}
	}
	few, many, all, is := 0.8125, 1.0, 16.0, 0.0
	if inColor {
		few, many, all, is = 0.015137, 0.025635, 4096, 1
	}
	kind := float64(len(kinds)) / all
	bare := float64(clear) / (float64(clear) + n)
	lit := float64(light)/n > 0.5
	switch {
	case bare > 0.4 && lit:
		return false // it would vanish on what is dark
	case inColor && kind < many && (float64(vivid)/n > 0.3 || lit && float64(vivid)/n > 0.1 || float64(tinted)/n > 0.5):
		return false // its colors mean something
	case kind < few:
		return true
	case kind > many:
		return false
	}
	return guess([4]float64{is, kind, bare, 1 - float64(full)/float64(nx*ny)})
}

// The numbers of the small network that Chromium asks about the pictures between.
var (
	hiddenLayer = [4][10]float64{
		{-0.5395925, 1.0959077, -0.17597094, -0.4285072, -0.21712089, 1.4012986, -0.5855553, -0.70614654, -0.062064886, -0.5437839},
		{-0.649716, 1.0601912, -0.7262911, -0.48824197, -0.52639145, 1.0102226, -1.0411589, 0.06166887, -0.36747804, 0.52063537},
		{-0.07893902, -0.19111331, 1.1349767, 0.027764082, 0.97498804, -0.55395865, 0.41212553, -1.2679249, -0.08333665, 0.24011981},
		{-0.16368213, -0.34899116, 1.1376189, -0.32918638, 1.3944765, -0.41318315, 1.4203483, 1.3305856, -0.43247902, -0.41368142},
	}
	hiddenBias = [10]float64{0, 0.20646189, 0.40772876, 0, 0.37665337, 0.17764202, 0.7681448, 0.41208938, 0, 0.011955431}
	last       = [10]float64{0.72293204, -1.5206894, 1.4882661, 0.16220081, 1.2976575, -1.4358501, 1.6453068, 1.8241436, -0.72892016, 0.13322808}
	lastBias   = -0.4214665
)

// guess is what that network says of a picture: whether it is in color, how many of the
// colors there are it has, how much of it is clear and how much is background.
func guess(of [4]float64) bool {
	sum := lastBias
	for j := range hiddenBias {
		v := hiddenBias[j]
		for i := range of {
			v += of[i] * hiddenLayer[i][j]
		}
		sum += max(v, 0) * last[j]
	}
	return sum > 0
}

func abs(v int) int { return max(v, -v) }
