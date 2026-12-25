package css

import (
	"image"
	"slices"
	"strings"
)

// BGLayer is one picture of a background or of a mask, the first of which is
// the topmost.
type BGLayer struct {
	BGPlace
	URL     string
	Img     image.Image // what is there, once it has been fetched
	Grad    *Gradient
	Density float64 // how many pixels of Img make a CSS pixel; 0 is one
	// Clip is the box it is painted in and Origin the one it is placed in:
	// border-box, padding-box or content-box, or text for Clip. Empty stands
	// for the initial value.
	Clip, Origin string
	Fixed        bool // to the window: background-attachment
}

// Shows reports whether there is something to paint in l.
func (l *BGLayer) Shows() bool { return l.Img != nil || l.Grad != nil }

// imageLayers reads a background-image or mask-image.
func imageLayers(v string, dark bool, on *Screen) []BGLayer {
	parts := splitTopCommas(v)
	out := make([]BGLayer, len(parts))
	any := false
	for i, part := range parts {
		if pic, d, ok := imageSet(part, on.ratio()); ok {
			part, out[i].Density = pic, d
		}
		if out[i].Grad = parseGradient(part, dark); out[i].Grad == nil {
			out[i].URL = parseBackgroundURL(part)
		}
		any = any || out[i].Grad != nil || out[i].URL != ""
	}
	if !any {
		return nil
	}
	return out
}

// bgProps are the properties of the layers of a background, and maskProps
// those of a mask, in the order of bgParts.all.
var (
	bgProps   = []string{"background-image", "background-size", "background-repeat", "background-position-x", "background-position-y", "background-origin", "background-clip", "background-attachment"}
	maskProps = []string{"mask-image", "mask-size", "mask-repeat", "mask-position-x", "mask-position-y", "mask-origin", "mask-clip"}
	bgIDs     = []propID{propBackgroundImage, propBGSize, propBGRepeat, propBGX, propBGY, propBGOrigin, propBGClip, propBGFixed}
	maskIDs   = []propID{propMaskImage, propMaskSize, propMaskRepeat, propMaskX, propMaskY, propMaskOrigin, propMaskClip}
)

// setLayer gives l the value v of the property at i in bgIDs.
func (l *BGLayer) setLayer(i int, v string) {
	switch i {
	case 1:
		l.setSize(v)
	case 2:
		l.setRepeat(v)
	case 3:
		l.setX(v)
	case 4:
		l.setY(v)
	case 5:
		l.Origin = bgBox(v)
	case 6:
		l.Clip = bgBox(v)
	case 7:
		l.Fixed = strings.EqualFold(strings.TrimSpace(v), "fixed")
	}
}

func bgBox(v string) string {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "border-box", "padding-box", "content-box", "text":
		return v
	}
	return ""
}

// layersOf puts the winning values of ids into layers that a wide keyword may
// have made.
func layersOf(old []BGLayer, ids []propID, has func(propID) bool, val func(propID) string, images func() []BGLayer) []BGLayer {
	any := false
	for i, id := range ids {
		if has(id) {
			if i == 0 {
				old = images()
			}
			any = any || i > 0
		}
	}
	if !any {
		return old
	}
	if len(old) == 0 {
		old = make([]BGLayer, 1)
	} else {
		old = slices.Clone(old)
	}
	for i, id := range ids {
		if i == 0 || !has(id) {
			continue
		}
		parts := splitTopCommas(val(id))
		for k := range old {
			old[k].setLayer(i, parts[k%len(parts)])
		}
	}
	return old
}

// inheritLayer gives layers what the property at i in bgIDs is in from.
func inheritLayer(layers, from []BGLayer, i int) []BGLayer {
	if i == 0 {
		return from
	}
	if len(layers) == 0 {
		layers = make([]BGLayer, 1)
	} else {
		layers = slices.Clone(layers)
	}
	if len(from) == 0 {
		from = make([]BGLayer, 1)
	}
	for k := range layers {
		l, f := &layers[k], &from[k%len(from)]
		switch i {
		case 1:
			l.Fit, l.W, l.H = f.Fit, f.W, f.H
		case 2:
			l.OnceX, l.Once = f.OnceX, f.Once
		case 3:
			l.X, l.Right = f.X, f.Right
		case 4:
			l.Y, l.Bottom = f.Y, f.Bottom
		case 5:
			l.Origin = f.Origin
		case 6:
			l.Clip = f.Clip
		case 7:
			l.Fixed = f.Fixed
		}
	}
	return layers
}

// sameLayers reports whether a and b are painted alike.
func sameLayers(a, b []BGLayer) bool {
	return slices.EqualFunc(a, b, func(x, y BGLayer) bool {
		return x.BGPlace == y.BGPlace && x.URL == y.URL && x.Density == y.Density && x.Grad == y.Grad && x.Clip == y.Clip && x.Origin == y.Origin && x.Fixed == y.Fixed
	})
}

func shows(layers []BGLayer) bool {
	return slices.ContainsFunc(layers, func(l BGLayer) bool { return l.URL != "" || l.Grad != nil })
}

// Pictured reports whether the background has more than a color.
func (st *Style) Pictured() bool { return shows(st.BG) }

// Pictures are the layers of the background, of the mask and of the border, the
// pictures in the content and the bullet, each of which may have a picture to
// fetch.
func (st *Style) Pictures() [5][]BGLayer {
	all := [5][]BGLayer{st.BG, st.Masks, nil, st.ContentPics, st.ListPic}
	if st.Frame != nil {
		all[2] = st.Frame.Of
	}
	return all
}

// Masked reports whether a mask hides parts of the element.
func (st *Style) Masked() bool { return shows(st.Masks) }

// ColorClip is the box that the background's color is painted in.
func (st *Style) ColorClip() string {
	if n := len(st.BG); n > 0 {
		return st.BG[n-1].Clip
	}
	return ""
}
