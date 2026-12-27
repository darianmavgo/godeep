package layout

import (
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
	skia "godeep/pkg/web/raster"
)

func TestDateParts(t *testing.T) {
	for _, c := range [][3]string{
		{"date", "2026-12-23", "2026-12-23"},
		{"date", "", "yyyy-mm-dd"},
		{"date", "2026-02-31", "yyyy-mm-dd"},
		{"time", "13:05", "01:05 PM"},
		{"time", "", "--:-- --"},
		{"datetime-local", "2026-12-23T00:30", "2026-12-23 12:30 AM"},
		{"month", "2026-12", "December 2026"},
		{"week", "2026-W52", "Week 52, 2026"},
		{"week", "2026-W54", "Week --, ----"},
	} {
		parts, _, _ := dateParts(c[0], forms.DateValues(c[0], c[1]))
		var got strings.Builder
		for _, p := range parts {
			got.WriteString(p.text)
		}
		if got.String() != c[2] {
			t.Errorf("%s %q shows %q, want %q", c[0], c[1], got.String(), c[2])
		}
	}
}

// field is the element with the id x.
func field(t *testing.T, html string) *dom.Node {
	t.Helper()
	doc, _ := styled(t, html)
	return doc.ByID("x")
}

func TestRangeValue(t *testing.T) {
	for _, c := range []struct {
		attrs   string
		v, part float64
	}{
		{"", 50, 0.5},
		{"value=30", 30, 0.3},
		{"value=300", 100, 1},
		{"min=10 max=20 value=14 step=5", 15, 0.5},
		{"max=1 value=0.25 step=any", 0.25, 0.25},
		{"min=0 max=10 step=4 value=10", 8, 0.8},
		{"min=5 max=5", 5, 0},
	} {
		v, part := RangeValue(field(t, `<input id=x type=range `+c.attrs+`>`))
		if math.Abs(v-c.v) > 1e-9 || math.Abs(part-c.part) > 1e-9 {
			t.Errorf("%q is %v at %v, want %v at %v", c.attrs, v, part, c.v, c.part)
		}
	}
}

func TestGaugeParts(t *testing.T) {
	for _, c := range []struct {
		attrs string
		part  float64
		worse int
	}{
		{"value=0.5", 0.5, 0},
		{"max=10 value=20", 1, 0},
		{"max=10 low=3 high=7 value=2", 0.2, 1},
		{"max=10 low=3 high=7 optimum=9 value=5", 0.5, 1},
		{"max=10 low=3 high=7 optimum=9 value=2", 0.2, 2},
		{"max=10 low=3 high=7 optimum=1 value=8", 0.8, 2},
	} {
		if part, worse := MeterPart(field(t, `<meter id=x `+c.attrs+`></meter>`)); part != c.part || worse != c.worse {
			t.Errorf("meter %q is %v, %d", c.attrs, part, worse)
		}
	}
	if _, known := ProgressPart(field(t, `<progress id=x></progress>`)); known {
		t.Error("a progress bar without a value has one")
	}
	if part, _ := ProgressPart(field(t, `<progress id=x max=4 value=1></progress>`)); part != 0.25 {
		t.Errorf("progress is %v", part)
	}
}

func TestCutMiddle(t *testing.T) {
	face := skia.NewFonts().Face("Go", 16, 400, false)
	const s = "No file chosen"
	if got := cutMiddle(face, s, 500); got != s {
		t.Errorf("with room it is %q", got)
	}
	got := cutMiddle(face, s, 60)
	if a, b, ok := strings.Cut(got, "…"); !ok || !strings.HasPrefix(s, a) || !strings.HasSuffix(s, b) || face.Measure(got) > 60 {
		t.Errorf("cut to %q", got)
	}
	if got := cutMiddle(face, s, 1); got != "" {
		t.Errorf("without room it is %q", got)
	}
}

// The sizes are Chromium's.
func TestFieldSizes(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><input id=c type=color><input id=r type=range><progress id=p></progress><meter id=m></meter>
<fieldset id=f style="width:200px"><legend id=l>Name</legend>x</fieldset>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	for id, want := range map[string][2]float64{"c": {50, 27}, "r": {129, 16}, "p": {160, 16}, "m": {80, 16}} {
		if b := root.ByID(id); b == nil || b.W != want[0] || b.H != want[1] {
			t.Errorf("%s is %+v, want %v", id, b, want)
		}
	}
	f, l := root.ByID("f"), root.ByID("l")
	if f == nil || l == nil || f.Legend == nil || l.Y != f.Y {
		t.Fatalf("the legend is not on the border: %+v in %+v", l, f)
	}
}

// The top margin of a legend does not count, and its bottom one does. The numbers are
// Chromium's.
func TestLegendMargins(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>body{margin:0;font:12px/14px Arial}</style>
<fieldset id=f style="border:none;margin:0;padding:8px"><legend id=l style="margin:8px 0;padding:0">Name</legend><div id=d>x</div></fieldset>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	if f, l, d := root.ByID("f"), root.ByID("l"), root.ByID("d"); l.Y != 0 || d.Y != 30 || f.H != 52 {
		t.Errorf("legend at %g, content at %g, %g high", l.Y, d.Y, f.H)
	}
}
