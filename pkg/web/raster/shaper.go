package skia

import (
	"slices"
	"sync"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype/tables"
	"github.com/go-text/typesetting/harfbuzz"
)

// shaper shapes text with one font, at any of its variations.
type shaper struct {
	mu sync.Mutex
	hb *harfbuzz.Font
}

// newShaper makes the shaper of a font that nobody else has seen yet.
//
// harfbuzz.NewFont makes filters that say quickly which glyphs a table has
// nothing for. Those of typesetting v0.3.5 (the newest in December 2026) leave
// glyphs out: setDigest.addRange stops as soon as one of its three masks is
// full, so Constantia has no kerning for small letters. While it makes them,
// each list of ranges begins with one of all glyphs, so that they say nothing.
func newShaper(font *gotext.Font) *shaper {
	var undo []func()
	defer func() {
		for _, f := range undo {
			f()
		}
	}()
	widen := func(c tables.Coverage) {
		if c, ok := c.(tables.Coverage2); ok && len(c.Ranges) > 0 {
			r := &c.Ranges[0]
			was := *r
			undo = append(undo, func() { *r = was })
			r.StartGlyphID, r.EndGlyphID = 0, 0xffff
		}
	}
	for _, l := range font.GSUB.Lookups {
		for _, t := range l.Subtables {
			widen(t.Cov())
		}
	}
	for _, l := range font.GPOS.Lookups {
		for _, t := range l.Subtables {
			widen(t.Cov())
		}
	}
	return &shaper{hb: harfbuzz.NewFont(gotext.NewFace(font))}
}

// shape shapes what is in buf with the variation that face is.
func (s *shaper) shape(buf *harfbuzz.Buffer, face *gotext.Face, features []harfbuzz.Feature) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if own := s.hb.Face(); !slices.Equal(own.Coords(), face.Coords()) {
		own.SetCoords(face.Coords())
	}
	buf.Shape(s.hb, features)
}
