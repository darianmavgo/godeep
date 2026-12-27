package devtools

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

var cutouts = []struct {
	command string
	points  map[image.Point]bool // whether each is covered
}{
	{`Overlay.setShowDisplayCutout {"displayCutoutConfig":{"shape":"notch","rect":{"x":300,"y":0,"width":200,"height":30},"upperRadius":6,"lowerRadius":20}}`,
		map[image.Point]bool{{300, 0}: false, {306, 0}: true, {302, 15}: true, {302, 28}: false, {400, 29}: true, {400, 31}: false, {497, 28}: false}},
	{`Overlay.setShowDisplayCutout {"displayCutoutConfig":{"shape":"pill","rect":{"x":300,"y":10,"width":120,"height":35},"borderRadius":17}}`,
		map[image.Point]bool{{301, 11}: false, {301, 27}: true, {360, 11}: true, {360, 8}: false, {418, 43}: false}},
	{`Overlay.setShowDisplayCutout {"displayCutoutConfig":{"shape":"circle","rect":{"x":380,"y":10,"width":30,"height":30},"cx":395,"cy":25,"radius":15}}`,
		map[image.Point]bool{{382, 12}: false, {395, 11}: true, {381, 25}: true, {395, 25}: true, {408, 38}: false}},
	{`Overlay.setShowDisplayCutout {"displayCutoutConfig":{"shape":"rectangle","rect":{"x":10,"y":10,"width":30,"height":30}}}`,
		map[image.Point]bool{{11, 11}: true, {38, 38}: true, {42, 20}: false}},
}

func TestCutoutLikeChromium(t *testing.T) {
	steps := []string{`CSS.enable `}
	for _, c := range cutouts {
		steps = append(steps, c.command)
	}
	for _, bad := range []string{`"shape":"star"`, `"shape":"pill"`, `"shape":"notch","upperRadius":1`, `"shape":"circle","cx":1,"cy":2`, `"shape":"circle","cx":-1,"cy":2`} {
		steps = append(steps, `Overlay.setShowDisplayCutout {"displayCutoutConfig":{"rect":{"x":0,"y":0,"width":10,"height":10},`+bad+`}}`)
	}
	steps = append(steps, `Overlay.setShowDisplayCutout {"displayCutoutConfig":{"shape":"pill"}}`, `Overlay.setShowDisplayCutout `, `Overlay.setShowHinge `)
	stylesLike(t, "cutouts", map[string]string{"/": "<!doctype html><p>x"}, steps...)
}

func TestCutoutPicture(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": "<!doctype html><p>x"})+"/")
	paint := func() *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
		draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
		o.s.Overlay().Paint(img, 1, 1)
		return img
	}
	run := func(step string) {
		method, params := cut(step)
		o.do(method, params)
	}
	for _, c := range cutouts {
		run(c.command)
		img := paint()
		for p, want := range c.points {
			if got := img.NRGBAAt(p.X, p.Y).R < 128; got != want {
				t.Errorf("%s: %v covered: %v", c.command, p, got)
			}
		}
	}
	run(`Overlay.setShowDisplayCutout `)
	if o.s.Overlay().Shows() {
		t.Error("the cutout stays")
	}
	run(`Overlay.setShowHinge {"hingeConfig":{"rect":{"x":390,"y":0,"width":24,"height":600},"outlineColor":{"r":255,"g":0,"b":0}}}`)
	if got, want := paint().NRGBAAt(400, 300), (color.NRGBA{38, 38, 38, 255}); got != want {
		t.Errorf("the fold is %v, not %v", got, want)
	}
	o.do("DOM.enable", "")
	o.do("Overlay.enable", "")
	run(`Overlay.highlightRect {"x":10,"y":10,"width":50,"height":50,"color":{"r":0,"g":0,"b":255}}`)
	if img := paint(); img.NRGBAAt(400, 300).R != 38 || img.NRGBAAt(30, 30) != (color.NRGBA{0, 0, 255, 255}) {
		t.Errorf("with a highlight the fold is %v and that %v", img.NRGBAAt(400, 300), img.NRGBAAt(30, 30))
	}
	run(`Overlay.disable `)
	if o.s.Overlay().Shows() {
		t.Error("the fold stays")
	}
}

func cut(step string) (method, params string) {
	for i := range step {
		if step[i] == ' ' {
			return step[:i], step[i+1:]
		}
	}
	return step, ""
}
