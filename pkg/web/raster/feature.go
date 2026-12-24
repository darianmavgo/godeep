package skia

import (
	"slices"
	"strconv"
	"strings"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"
)

// usual are the features that text has when nothing is said.
var usual = []string{"kern", "liga", "clig", "calt", "ccmp", "locl", "rlig"}

// Featured is the same font with features on or off, given as in CSS's
// font-feature-settings: "cv02", "tnum", "liga" 0. Those that the font lacks
// don't count.
func (f *Face) Featured(list string) *Face {
	if f == nil || f.fonts == nil || list == "" && f.key.features == "" {
		return f
	}
	f.shapes.mu.Lock()
	other, ok := f.shapes.featured[list]
	f.shapes.mu.Unlock()
	if ok {
		return other
	}
	var has []string
	for x := range strings.SplitSeq(list, ",") {
		x = strings.TrimSpace(x)
		if len(x) < 6 || !f.has(x[1:5]) || len(x) == 6 && f.key.gap == 0 && slices.Contains(usual, x[1:5]) {
			continue
		}
		has = append(has, x)
	}
	key := f.key
	key.features = strings.Join(has, ",")
	other = f
	if key != f.key {
		other = f.fonts.faceOf(key)
	}
	if !f.waits() {
		f.shapes.mu.Lock()
		if f.shapes.featured == nil || len(f.shapes.featured) > 100 {
			f.shapes.featured = map[string]*Face{}
		}
		f.shapes.featured[list] = other
		f.shapes.mu.Unlock()
	}
	return other
}

// featuresOf reads what Featured made.
func featuresOf(list string) (out []harfbuzz.Feature) {
	if list == "" {
		return nil
	}
	for x := range strings.SplitSeq(list, ",") {
		f := allOf(x[1:5])
		if len(x) > 6 {
			n, _ := strconv.ParseUint(x[7:], 10, 32)
			f.Value = uint32(n)
		}
		out = append(out, f)
	}
	return out
}

func hasFeature(font *gotext.Font, tag string) bool {
	want := opentype.MustNewTag(tag)
	is := func(x gotext.Feature) bool { return x.Tag == want }
	return font != nil && (slices.ContainsFunc(font.GSUB.Features, is) || slices.ContainsFunc(font.GPOS.Features, is))
}

// faceOf is faceLocked for who hasn't the lock. A font that makes it panic must
// not leave it locked for other pages.
func (fs *Fonts) faceOf(key fontKey) *Face {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.faceLocked(key)
}
