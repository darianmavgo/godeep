package css

import (
	"slices"
	"strings"
)

// BorderImage is a picture that is cut into nine parts to make the border.
type BorderImage struct {
	Of     []BGLayer // the picture, one of them
	Slice  [4]Length // where it is cut, from its top, right, bottom and left: numbers are its pixels
	Fill   bool      // the part in the middle is painted too
	Width  [4]Length // of the parts: numbers are times the width of the border, auto is that of the slice
	Outset [4]Length // how far they stick out of the box: numbers are times the width of the border
	Repeat [2]string // of the sides across and down: stretch, repeat, round or space
}

var borderImageIDs = [5]propID{propBorderImageSource, propBorderImageSlice, propBorderImageWidth, propBorderImageOutset, propBorderImageRepeat}

var borderImageNames = [5]string{"border-image-source", "border-image-slice", "border-image-width", "border-image-outset", "border-image-repeat"}

// borderImageParts are the values of borderImageNames in one of border-image.
func borderImageParts(val string) [5]string {
	out := [5]string{"none", "100%", "1", "0", "stretch"}
	at, repeats := 1, []string(nil)
	var sizes [5][]string
	for i, part := range splitTop(val, '/') {
		for _, w := range tokenize(part) {
			low := strings.ToLower(w)
			switch {
			case low == "stretch" || low == "repeat" || low == "round" || low == "space":
				repeats = append(repeats, low)
			case low == "none" || strings.Contains(low, "gradient(") || strings.HasPrefix(low, "url(") || strings.Contains(low, "image-set("):
				out[0] = w
			default:
				if at = i + 1; at < 4 {
					sizes[at] = append(sizes[at], w)
				}
			}
		}
	}
	for i := 1; i < 4; i++ {
		if len(sizes[i]) > 0 {
			out[i] = strings.Join(sizes[i], " ")
		}
	}
	if len(repeats) > 0 {
		out[4] = strings.Join(repeats, " ")
	}
	return out
}

func fourOf(val string) (out [4]Length, ok bool) {
	sides := boxSides(strings.TrimSpace(val))
	if sides == nil {
		return out, false
	}
	for i, s := range sides {
		if strings.EqualFold(s, "auto") {
			out[i] = Length{Unit: UnitAuto}
		} else if v, plain := plainNumber(s); plain && !strings.HasSuffix(s, "%") {
			out[i] = Length{Unit: UnitNumber, Value: max(0, v)}
		} else if out[i], ok = parseLen(s); !ok {
			return out, false
		}
	}
	return out, true
}

// borderImage is the one that the winning values make, or nil.
func (st *Style) borderImage(has func(propID) bool, val func(propID) string) *BorderImage {
	parts := [5]string{"none", "100%", "1", "0", "stretch"}
	for i, id := range borderImageIDs {
		if has(id) {
			parts[i] = val(id)
		}
	}
	b := &BorderImage{Of: imageLayers(parts[0], st.UsedDarkScheme, st.on), Repeat: [2]string{"stretch", "stretch"}}
	if len(b.Of) == 0 {
		return nil
	}
	b.Of = b.Of[:1]
	slice := slices.DeleteFunc(strings.Fields(strings.ToLower(parts[1])), func(w string) bool {
		b.Fill = b.Fill || w == "fill"
		return w == "fill"
	})
	var ok bool
	if b.Slice, ok = fourOf(strings.Join(slice, " ")); !ok {
		b.Slice, _ = fourOf("100%")
	}
	if b.Width, ok = fourOf(parts[2]); !ok {
		b.Width, _ = fourOf("1")
	}
	b.Outset, _ = fourOf(parts[3])
	if f := strings.Fields(strings.ToLower(parts[4])); len(f) > 0 {
		b.Repeat = [2]string{f[0], f[len(f)-1]}
	}
	return b
}
