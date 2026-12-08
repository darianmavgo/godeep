package layout

import (
	"image"
	"testing"
	"unicode/utf8"

	"godeep/pkg/gdl"
)

// mono8 measures every rune as 8 device pixels wide and 16 high: plain
// arithmetic, so each box below can be worked out by hand.
func mono8(font string, bold bool, size float64, s string) (float64, float64) {
	return float64(8 * utf8.RuneCountInString(s)), 16
}

func doc(t *testing.T, src string) *gdl.Doc {
	t.Helper()
	d, err := gdl.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func want(t *testing.T, b *Box, id string, r image.Rectangle) {
	t.Helper()
	x := b.Find(id)
	if x == nil {
		t.Fatalf("no box %s", id)
	}
	if x.Rect != r {
		t.Errorf("%s at %v, want %v", id, x.Rect, r)
	}
}

func TestBar(t *testing.T) {
	d := doc(t, `@doc "bar";
bar: row { height: var(--h); padding: 0 8px; gap: 6px; align: center;
  logo: icon { size: 20px; }
  title: text { text: "godeep"; }
  spacer {}
  clock: text { text: "15:04"; }
}`)
	b := Layout(d, image.Rect(0, 0, 1000, 600), Env{Vars: map[string]string{"h": "32px"}, Measure: mono8})
	want(t, b, "bar", image.Rect(0, 0, 1000, 32))
	want(t, b, "logo", image.Rect(8, 6, 28, 26))        // 20x20, centered in 32
	want(t, b, "title", image.Rect(34, 8, 82, 24))      // after logo + 6 gap: 6 runes x 8
	want(t, b, "clock", image.Rect(952, 8, 992, 24))    // pushed right by the spacer, 8 px padding
	want(t, b, "spacer-1", image.Rect(88, 16, 946, 16)) // takes the rest; align center: no height, on the middle line
}

func TestScaleAndJustify(t *testing.T) {
	d := doc(t, `@doc "d";
r: row { justify: space-between; padding: 4px;
  a: box { width: 10px; height: 10px; }
  b: box { width: 10px; height: 10px; }
  c: box { width: 10px; height: 10px; }
}`)
	b := Layout(d, image.Rect(0, 0, 200, 100), Env{Scale: 2})
	// Scale 2: padding 8, boxes 20; free 184-60 = 124 → 62 between.
	want(t, b, "a", image.Rect(8, 8, 28, 28))
	want(t, b, "b", image.Rect(90, 8, 110, 28))
	want(t, b, "c", image.Rect(172, 8, 192, 28))
}

func TestColGrowAndClamp(t *testing.T) {
	d := doc(t, `@doc "d";
c: col { gap: 10px;
  top: box { height: 20px; }
  mid: box { grow: 1; max-height: 100px; }
  bot: box { grow: 1; }
  hid: box { height: 50px; visible: no; }
}`)
	b := Layout(d, image.Rect(0, 0, 300, 400), Env{})
	want(t, b, "top", image.Rect(0, 0, 300, 20))
	// free = 400 - 20 - 2*10 = 360, half each, mid clamped to 100.
	want(t, b, "mid", image.Rect(0, 30, 300, 130))
	want(t, b, "bot", image.Rect(0, 140, 300, 320))
	if h := b.Find("hid"); h != nil {
		t.Errorf("hidden node laid out at %v", h.Rect)
	}
}

func TestShrink(t *testing.T) {
	d := doc(t, `@doc "d";
r: row {
  a: text { text: "aaaaaaaaaa"; }
  b: text { text: "bbbbbbbbbb"; }
  fixed: box { width: 40px; }
}`)
	b := Layout(d, image.Rect(0, 0, 120, 20), Env{Measure: mono8})
	// 80+80+40 = 200 in 120: the two texts give up 80 between them.
	want(t, b, "a", image.Rect(0, 0, 40, 20))
	want(t, b, "b", image.Rect(40, 0, 80, 20))
	want(t, b, "fixed", image.Rect(80, 0, 120, 20))
}

func TestStackAndMargin(t *testing.T) {
	d := doc(t, `@doc "d";
s: stack { align: center;
  bg: box { align-self: stretch; }
  dot: box { width: 10px; height: 10px; }
  pad: box { align-self: stretch; margin: 5px 10px; }
}`)
	b := Layout(d, image.Rect(0, 0, 100, 50), Env{})
	want(t, b, "bg", image.Rect(0, 0, 100, 50))
	want(t, b, "dot", image.Rect(45, 20, 55, 30))
	want(t, b, "pad", image.Rect(10, 5, 90, 45))
}

func TestHit(t *testing.T) {
	d := doc(t, `@doc "d";
r: row { a: box { width: 10px; } b: box { width: 10px; } }`)
	b := Layout(d, image.Rect(0, 0, 100, 10), Env{})
	if h := b.Hit(image.Pt(15, 5)); h == nil || h.Node.ID != "b" {
		t.Errorf("hit %v", h)
	}
	if h := b.Hit(image.Pt(50, 5)); h == nil || h.Node.ID != "r" {
		t.Errorf("hit background %v", h)
	}
	if h := b.Hit(image.Pt(500, 5)); h != nil {
		t.Errorf("hit outside %v", h)
	}
}

func TestShrinkWeights(t *testing.T) {
	d := doc(t, `@doc "d";
r: row {
  title: text { text: "aaaaaaaaaa"; shrink: 3; }
  clock: text { text: "12:00"; shrink: 0; }
  rest: text { text: "bbbbb"; }
}`)
	b := Layout(d, image.Rect(0, 0, 120, 20), Env{Measure: mono8})
	// 80+40+40 = 160 in 120: weights 80*3 and 40*1 share the 40 over:
	// title gives up 40*240/280, rest 40*40/280; the clock keeps 40.
	want(t, b, "title", image.Rect(0, 0, 46, 20))
	want(t, b, "clock", image.Rect(46, 0, 86, 20))
	want(t, b, "rest", image.Rect(86, 0, 120, 20))
}
