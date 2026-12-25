package css

import "slices"

// Part is a part inside a form field that a page may style.
type Part int

const (
	PartFileButton Part = iota
	PartTrack           // of a slider
	PartThumb
	PartSwatchRoom // around the color
	PartSwatch
	PartBar // of a <progress>
	PartDone
	PartSpin // the arrows of a number
	parts
)

// Parts has the styles of those that an element has, nil for the others.
type Parts [parts]*Style

var partNames = [parts]string{"file-selector-button", "-webkit-slider-runnable-track", "-webkit-slider-thumb", "-webkit-color-swatch-wrapper", "-webkit-color-swatch", "-webkit-progress-bar", "-webkit-progress-value", "-webkit-inner-spin-button"}

// partName is the name that the part of an old one has now, or "".
func partName(name string) string {
	if name == "-webkit-file-upload-button" {
		name = "file-selector-button"
	}
	if slices.Contains(partNames[:], name) {
		return name
	}
	return ""
}

// partsIn is the first of the parts that the element has, and the one after them.
func partsIn(tag, typ string) (from, to Part) {
	switch {
	case tag == "progress":
		return PartBar, PartSpin
	case tag != "input":
	case typ == "number":
		return PartSpin, parts
	case typ == "file":
		return PartFileButton, PartTrack
	case typ == "range":
		return PartTrack, PartSwatchRoom
	case typ == "color":
		return PartSwatchRoom, PartBar
	}
	return 0, 0
}

func (a *Parts) equal(b *Parts, same func(a, b *Style) bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	for i := range a {
		if !same(a[i], b[i]) {
			return false
		}
	}
	return true
}
