package devtools

import (
	"image/color"
	"testing"
)

// The media of a whole style sheet, also if it is for all.
func TestStylesOfSheetMedia(t *testing.T) {
	stylesLike(t, "sheetmedia", map[string]string{
		"/a.css": "p { left: 1px }",
		"/": `<!doctype html><style media="all">p { color: red }</style><style media=" ALL ">p { top: 1px }</style><style media="">p { right: 1px }</style>
<style media="screen, print">p { bottom: 1px }</style><link rel=stylesheet href=a.css media=all><p id=p>x<input type=range id=r>`},
		`CSS.enable`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#p"}`,
		`CSS.getMediaQueries`,
	)
}

// A slider that the browser draws has a background, which isn't seen.
func TestSliderBackground(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><body style="margin:0;background:#8c8"><input type=range id=r style="margin:0;display:block;width:200px;height:40px;border:4px solid blue"><input type=range style="margin:0;display:block;width:200px;height:40px;appearance:none">`})
	o := newOwn(t, at+"/")
	if got := o.b.page.ComputedStyle(o.b.page.Doc.ByID("r"), "background-color"); got != "rgb(255, 255, 255)" {
		t.Errorf("it is said to be %s", got)
	}
	pic := o.picture()
	for y, want := range map[int]color.NRGBA{1: {0x88, 0xcc, 0x88, 255}, 8: {0x88, 0xcc, 0x88, 255}, 54: {255, 255, 255, 255}} {
		if got := pic.NRGBAAt(150, y); got != want {
			t.Errorf("at %d it is %v, not %v", y, got, want)
		}
	}
}
