package skia

import (
	"bytes"
	"os"
	"slices"
	"testing"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"
)

// A shaper that has shaped other text, with other features and variations of
// its font, gives what a new one does.
func TestShaperIsLikeNew(t *testing.T) {
	read := 0
	for _, file := range []string{"bahnschrift.ttf", "SitkaVF.ttf", "SegUIVar.ttf", "constan.ttf"} {
		raw, err := os.ReadFile(`C:\Windows\Fonts\` + file)
		if err != nil {
			continue
		}
		read++
		faces, err := gotext.ParseTTC(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		font := faces[0].Font
		shape := func(sh *shaper, face *gotext.Face, text string, features []harfbuzz.Feature) ([]harfbuzz.GlyphInfo, []harfbuzz.GlyphPosition) {
			b := sh.buffer(face)
			defer sh.done(b)
			b.buf.AddRunes([]rune(text), 0, -1)
			b.buf.Props = harfbuzz.SegmentProperties{Direction: harfbuzz.LeftToRight, Script: language.Latin, Language: "en"}
			sh.shape(b.buf, face, features)
			return slices.Clone(b.buf.Info), slices.Clone(b.buf.Pos)
		}
		used := newShaper(font)
		for round := range 2 {
			for _, weight := range []float32{300, 400, 700, 900} {
				for _, width := range []float32{75, 100} {
					for _, features := range [][]harfbuzz.Feature{nil, notJoined, {allOf("smcp")}, {allOf("tnum")}} {
						for _, text := range []string{"office $100 AVAT", "To", "fi"} {
							face := gotext.NewFace(font)
							face.SetVariations([]gotext.Variation{{Tag: opentype.MustNewTag("wght"), Value: weight}, {Tag: opentype.MustNewTag("wdth"), Value: width}})
							info, pos := shape(used, face, text, features)
							info2, pos2 := shape(newShaper(font), face, text, features)
							if !slices.EqualFunc(info, info2, func(a, b harfbuzz.GlyphInfo) bool { return a.Glyph == b.Glyph && a.Cluster == b.Cluster }) || !slices.Equal(pos, pos2) {
								t.Fatalf("%s at %v, %v, round %d: %q with %v is not what a new shaper gives", file, weight, width, round, text, features)
							}
						}
					}
				}
			}
		}
		if n := len(used.spare); n == 0 || n > maxSpares {
			t.Errorf("%s: %d buffers are kept", file, n)
		}
	}
	if read == 0 {
		t.Skip("this system has none of the fonts")
	}
}

func BenchmarkMeasureShaped(b *testing.B) {
	f := NewFonts().Face("sans-serif", 16, 400, false)
	b.ReportAllocs()
	for b.Loop() {
		f.shapes.texts = nil
		f.Measure("e\u0301te\u0301")
	}
}
