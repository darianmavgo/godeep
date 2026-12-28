package content

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"weak"

	"github.com/darianmavgo/gomium/web/dom"
)

// A page can offer a picture in several files: in the srcset of an img, and in
// the source elements of the picture element around it. The browser takes one
// by the size the picture is shown at.

// candidate is a file of a srcset.
type candidate struct {
	src     string
	density float64 // pixels of the file for a CSS pixel
	width   float64 // of the file, if that is what the srcset says
}

const htmlSpace = " \t\r\n\f"

// parseSrcset reads a srcset. A candidate with a descriptor that makes no
// sense is left out.
func parseSrcset(s string) []candidate { return srcsetOf(s, func(string) {}) }

// srcsetOf is parseSrcset, and says what is wrong as Chromium's console does.
func srcsetOf(s string, say func(string)) []candidate {
	var out []candidate
	for {
		s = strings.TrimLeft(s, htmlSpace+",")
		if s == "" {
			return out
		}
		end := strings.IndexAny(s, htmlSpace)
		if end < 0 {
			end = len(s)
		}
		c := candidate{src: s[:end], density: 1}
		s = s[end:]
		if whole := strings.TrimRight(c.src, ","); whole != c.src {
			c.src = whole
			out = append(out, c)
			continue
		}
		var words []string
		words, s = descriptors(s)
		if wrong := c.describe(words); wrong == "" {
			out = append(out, c)
		} else {
			say("Failed parsing 'srcset' attribute value since " + wrong)
			say("Dropped srcset candidate " + quoted(c.src))
		}
	}
}

// descriptors cuts what follows an address, up to the next comma, into words. In
// parentheses neither spaces nor commas count.
func descriptors(s string) (words []string, rest string) {
	start, inside := -1, false
	end := func(at int) {
		if start >= 0 {
			words = append(words, s[start:at])
		}
		start = -1
	}
	for i := range len(s) {
		c := s[i]
		switch {
		case inside:
			inside = c != ')'
		case c == ',':
			end(i)
			return words, s[i+1:]
		case strings.IndexByte(htmlSpace, c) >= 0:
			end(i)
		default:
			inside = c == '('
			if start < 0 {
				start = i
			}
		}
	}
	end(len(s))
	return words, ""
}

// describe reads the descriptors of c, and says what is wrong with them, "" if they make sense.
func (c *candidate) describe(words []string) (wrong string) {
	var high, wide, dense bool
	for _, w := range words {
		text, unit := w[:len(w)-1], w[len(w)-1]
		switch unit {
		case 'w', 'h':
			if dense || unit == 'w' && wide || unit == 'h' && high {
				return "it has multiple '" + string(unit) + "' descriptors or a mix of 'x' and '" + string(unit) + "' descriptors."
			}
			v, err := strconv.ParseInt(text, 10, 32)
			if err != nil || v <= 0 || text[0] == '+' {
				return "its '" + string(unit) + "' descriptor is invalid."
			}
			if unit == 'h' {
				high = true
			} else {
				c.width, wide = float64(v), true
			}
		case 'x':
			if dense || wide || high {
				return "it has multiple 'x' descriptors or a mix of 'x' and 'w'/'h' descriptors."
			}
			v, ok := validFloat(text)
			if !ok || v < 0 {
				return "its 'x' descriptor is invalid."
			}
			c.density, dense = v, true
		default:
			return "it has an unknown descriptor."
		}
	}
	if high && !wide {
		return "it has an 'h' descriptor and no 'w' descriptor."
	}
	return ""
}

// quoted is s as Blink writes JSON.
func quoted(s string) string {
	b, _ := json.Marshal(s)
	return strings.NewReplacer(`\u0026`, "&", `\u003c`, `\u003C`, `\u003e`, `\u003E`).Replace(string(b))
}

// srcsetFor is the srcset of n, and the console hears of what is wrong with each once.
func (p *Page) srcsetFor(n *dom.Node, set string) []candidate {
	q := p.tells()
	return srcsetOf(set, func(text string) {
		if key := [2]string{set, text}; q != nil && !p.badSrcsets[key] {
			if p.badSrcsets == nil {
				p.badSrcsets = map[[2]string]bool{}
			}
			p.badSrcsets[key] = true
			q.showEntry(ConsoleEntry{Source: FromOther, Level: "warn", URL: p.address(), Text: text})
		}
	})
}

// validFloat reads a floating-point number as HTML writes it.
func validFloat(s string) (float64, bool) {
	digits := func(i int) int {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i
	}
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	whole := digits(i)
	at := whole
	if at < len(s) && s[at] == '.' {
		if at = digits(whole + 1); at == whole+1 {
			return 0, false
		}
	}
	if at == i {
		return 0, false
	}
	if at < len(s) && (s[at] == 'e' || s[at] == 'E') {
		at++
		if at < len(s) && (s[at] == '+' || s[at] == '-') {
			at++
		}
		if i = digits(at); i == at {
			return 0, false
		}
		at = i
	}
	if at != len(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return min(v, math.MaxFloat32), err == nil || v != 0
}

// pick is the file for a screen with ratio pixels for each CSS pixel, by the
// rule of Chromium 162: the smallest that is sharp enough. A larger one is taken
// if it is here already.
func pick(all []candidate, slot, ratio float64, here func(src string) bool) candidate {
	var sorted []candidate
	for _, c := range all {
		if c.width > 0 {
			c.density = min(c.width/slot, math.MaxFloat32)
		}
		at := len(sorted)
		for at > 0 && sorted[at-1].density > c.density {
			at--
		}
		if at > 0 && sorted[at-1].density == c.density {
			continue // the first of two counts
		}
		sorted = append(sorted, candidate{})
		copy(sorted[at+1:], sorted[at:])
		sorted[at] = c
	}
	if len(sorted) == 0 {
		return candidate{}
	}
	at := 0
	for at < len(sorted)-1 && sorted[at].density < ratio {
		at++
	}
	for i := len(sorted) - 1; i > at; i-- {
		if src := sorted[i].src; strings.HasPrefix(src, "data:") || here != nil && here(src) {
			return sorted[i]
		}
	}
	return sorted[at]
}

// imageTypes are the types of pictures that Gomium shows.
var imageTypes = map[string]bool{
	"image/png": true, "image/apng": true, "image/jpeg": true, "image/jpg": true, "image/gif": true, "image/webp": true,
	"image/avif": true, "image/jxl": true, "image/svg+xml": true, "image/bmp": true, "image/x-icon": true, "image/vnd.microsoft.icon": true,
}

// choosePicture works out which file img n shows, and remembers it if there was a
// choice.
func (p *Page) choosePicture(n *dom.Node) string {
	if isSVGPicture(n) {
		return svgPictureSrc(n)
	}
	inPicture := n.Parent != nil && n.Parent.Tag == "picture"
	src, set := strings.TrimSpace(n.Get("src")), n.Get("srcset")
	key := weak.Make(n)
	if n.Tag != "img" || !inPicture && set == "" {
		delete(p.chosen, key)
		n.Density = 0
		return src
	}
	screen := p.screen()
	slot := func(sizes string) float64 {
		if w := p.autoSize(n, sizes); w > 0 {
			return w
		}
		return screen.Sizes(sizes)
	}
	from := func(set, sizes string) candidate {
		all := p.srcsetFor(n, set)
		if src != "" {
			usual := true // src is for one pixel in a pixel, if no width is given
			for _, c := range all {
				usual = usual && c.width == 0
			}
			if usual {
				all = append(all, candidate{src: src, density: 1})
			}
		}
		return pick(all, slot(sizes), p.PixelRatio(), p.loadedPicture(n))
	}
	var c candidate
	if inPicture {
		for _, s := range n.Parent.Children {
			if s == n {
				break
			}
			if s.Tag == "source" && s.HasAttr("src") {
				p.deprecated("PictureSourceSrc", n)
			}
			if s.Tag != "source" || s.Get("srcset") == "" {
				continue
			}
			if m := strings.TrimSpace(s.Get("media")); m != "" && !screen.Matches(m) {
				continue
			}
			typ, _, _ := strings.Cut(strings.ToLower(s.Get("type")), ";")
			if typ = strings.TrimSpace(typ); typ != "" && !p.canShow(typ) {
				continue
			}
			if all := p.srcsetFor(s, s.Get("srcset")); len(all) > 0 {
				c = pick(all, slot(s.Get("sizes")), p.PixelRatio(), p.loadedPicture(n))
				break
			}
		}
	}
	if c.src == "" {
		c = from(set, n.Get("sizes"))
	}
	if p.chosen == nil {
		p.chosen = map[weak.Pointer[dom.Node]]string{}
	}
	p.chosen[key] = c.src
	n.Density = float32(c.density)
	return c.src
}

// imageSrc is the file that n shows, as it was chosen last.
func (p *Page) imageSrc(n *dom.Node) string {
	if isSVGPicture(n) {
		return svgPictureSrc(n)
	}
	if len(p.chosen) > 0 {
		if src, ok := p.chosen[weak.Make(n)]; ok {
			return src
		}
	}
	return strings.TrimSpace(n.Get("src"))
}

// chooseAgain loads other files for the pictures that the new size of the
// window asks for.
func (p *Page) chooseAgain() {
	if p.Runtime == nil || p.JSDOM == nil {
		return
	}
	for key, was := range p.chosen {
		n := key.Value()
		if n == nil {
			delete(p.chosen, key)
		} else if p.choosePicture(n) != was {
			p.loadPicture(n, false, true)
		}
	}
}

// loadedPicture tells whether the page has a file already that n could show.
func (p *Page) loadedPicture(n *dom.Node) func(src string) bool {
	return func(src string) bool {
		if p.fetcher == nil {
			return false
		}
		if turn := p.turns[n]; turn != nil { // it is for the file that n loads
			defer func() { p.turns[n] = turn }()
		}
		return p.atHand(&imageJob{ref: src, from: p.from(n)}) != nil
	}
}

// pictureNow is for an img that chooses its file again in a script. It reports
// whether the file is there: any other waits until the script has ended.
func (p *Page) pictureNow(n *dom.Node) bool {
	src := p.choosePicture(n)
	if src == "" {
		p.clearPicture(n)
		return false
	}
	if p.fetcher == nil || p.Runtime == nil {
		return false
	}
	if p.loadedPicture(n)(src) {
		p.loadPicture(n, false, false)
		return true
	}
	p.imageEvents.loading(n, src)
	return false
}

// clearPicture takes from n what it shows, and what it loads.
func (p *Page) clearPicture(n *dom.Node) {
	key := weak.Make(n)
	delete(p.imageEvents.changing, key)
	delete(p.imageEvents.turn, key)
	delete(p.broken, key)
	p.setBroken(n, false)
	if p.picture(n) != nil {
		p.dropPicture(n)
		p.boxDirty, p.frameDirty = true, true
	}
}
