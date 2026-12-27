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
	mu     sync.Mutex
	hb     *harfbuzz.Font
	spare  []spareBuffer
	widest float64   // the room for any letter, in parts of the size, 0 if that isn't known
	names  [2]string // see fontNames
}

// spareBuffer is a buffer that nobody uses now, and the variation of the font
// it is for. A buffer keeps the plans it has made for a set of features, which
// cost far more than shaping a word, but doesn't note the variation in them.
type spareBuffer struct {
	buf    *harfbuzz.Buffer
	coords []tables.Coord
	uses   int
}

// A buffer never forgets a plan, and pages choose the features and the
// variations, so there is an end to both.
const (
	maxSpares = 16
	spareUses = 4096
)

// buffer is an empty buffer for text to shape with face. done takes it back.
func (s *shaper) buffer(face *gotext.Face) spareBuffer {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, b := range s.spare {
		if slices.Equal(b.coords, face.Coords()) {
			s.spare = slices.Delete(s.spare, i, i+1)
			if b.uses >= spareUses {
				break
			}
			b.uses++
			b.buf.Clear()
			return b
		}
	}
	return spareBuffer{buf: harfbuzz.NewBuffer(), coords: slices.Clone(face.Coords())}
}

// done takes back a buffer whose results have been read. One that a damaged
// font made shape panic with is not to be given back.
func (s *shaper) done(b spareBuffer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.spare) == maxSpares {
		s.spare = slices.Delete(s.spare, 0, 1)
	}
	s.spare = append(s.spare, b)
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
