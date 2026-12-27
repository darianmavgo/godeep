package content

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// What an emulated device has around the page, and what it can't show.

// tiers are what navigator.cpuPerformance counts.
var tiers = []string{"unknown", "low", "mid", "high", "ultra"}

// textScales are the sizes that text can have on a device
// (FontSizeFunctions::SnapToClosestFontScaleBucket).
var textScales = []float64{0.85, 1, 1.15, 1.3, 1.5, 1.8, 2, 2.5, 3, 3.5}

// textScale is how much larger the person's text is, for a page that says it minds: with
// <meta name="text-scale" content="scale">, the first one of its kind.
func (p *Page) textScale() float64 {
	if p.emu.Emulation == nil || p.emu.TextScale <= 0 || p.Doc == nil {
		return 1
	}
	var first *dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if first == nil && n.Tag == "meta" && n.NS == "" && strings.EqualFold(n.Get("name"), "text-scale") {
			first = n
		}
	})
	if first == nil || !strings.EqualFold(first.Get("content"), "scale") {
		return 1
	}
	return slices.MinFunc(textScales, func(a, b float64) int {
		if math.Abs(a-p.emu.TextScale) < math.Abs(b-p.emu.TextScale) {
			return -1
		}
		return 1
	})
}

func (p *Page) textSize(px int) int { return int(math.Round(float64(px) * p.textScale())) }

// env is what env() stands for in the page if it isn't what a common window has, else nil.
func (p *Page) env() map[string]string {
	if p.emu.Emulation == nil || len(p.emu.Insets) == 0 && p.emu.TextScale <= 0 {
		return nil
	}
	out := map[string]string{"preferred-text-scale": strconv.FormatFloat(p.textScale(), 'g', 6, 64)}
	maps.Copy(out, p.emu.Insets)
	return out
}

// Env are the variables of the browser that the page's styles can use, with their values.
func (p *Page) Env() map[string]string {
	out := map[string]string{"preferred-text-scale": "1"}
	for _, n := range []string{"bottom", "height", "left", "right", "top", "width"} {
		out["keyboard-inset-"+n] = "0px"
	}
	for _, n := range []string{"bottom", "left", "right", "top"} {
		out["safe-area-inset-"+n], out["safe-area-max-inset-"+n] = "0px", "0px"
	}
	maps.Copy(out, p.env())
	return out
}

// checkEnv has the stylesheets read again if env() stands for something else in them.
func (p *Page) checkEnv() {
	if now := p.env(); !maps.Equal(now, p.sheets.env) {
		p.sheets.env = now
		p.InvalidateSheets()
	}
}

// withEnv is a style of the page with what env() stands for.
func withEnv(text string, env map[string]string) string {
	if env == nil || !strings.Contains(text, "env(") {
		return text
	}
	return css.EnvIn(text, env)
}

// canShow reports whether the page has pictures of a type.
func (p *Page) canShow(typ string) bool {
	no := p.noImages.Load()
	return imageTypes[typ] && (no == nil || !slices.Contains(*no, typ))
}

// acceptImage is the Accept header of the page's requests for pictures. Any goroutine may ask.
func (p *Page) acceptImage() string {
	s := p.fetcher.AcceptImage()
	if no := p.noImages.Load(); no != nil {
		for _, typ := range *no {
			s = strings.Replace(s, typ+",", "", 1)
		}
	}
	return s
}

// refuses is an error if the device can't show the picture in b. Any goroutine may ask.
func (p *Page) refuses(b []byte) error {
	if no := p.noImages.Load(); no != nil {
		for _, typ := range *no {
			if looksLike(pictureKind(typ), b) {
				return fmt.Errorf("the emulated device can't show %s", typ)
			}
		}
	}
	return nil
}

// ScreenSeen is what media queries go by, to be compared with that of later.
type ScreenSeen struct {
	w, h, ratio float64
	dark        bool
	as          *css.Device
}

// SeeScreen is what the page's media queries go by now.
func (p *Page) SeeScreen() ScreenSeen {
	return ScreenSeen{p.viewportW, p.viewportH, p.PixelRatio(), p.DarkMode(), p.emu.media}
}
