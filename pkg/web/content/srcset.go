package content

import (
	"math"
	"strconv"
	"strings"
	"weak"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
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

// parseSrcset reads a srcset. A candidate with a descriptor that makes no
// sense is left out.
func parseSrcset(s string) []candidate {
	const space = " \t\r\n\f"
	var out []candidate
	for {
		s = strings.TrimLeft(s, space+",")
		if s == "" {
			return out
		}
		end := strings.IndexAny(s, space)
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
		words := s
		depth := 0
		s = ""
		for i := range words {
			switch words[i] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if words[i] == ',' && depth <= 0 {
				words, s = words[:i], words[i+1:]
				break
			}
		}
		ok := true
		for _, w := range strings.Fields(words) {
			v, err := strconv.ParseFloat(w[:len(w)-1], 64)
			switch unit := w[len(w)-1]; {
			case err != nil || v < 0:
				ok = false
			case unit == 'x' && v > 0:
				c.density = v
			case unit == 'w' && v > 0:
				c.width = v
			case unit != 'h':
				ok = false
			}
		}
		if ok {
			out = append(out, c)
		}
	}
}

// slotSize is how wide a picture is by a sizes attribute.
func slotSize(sizes string, vw float64, media func(string) bool) float64 {
	depth, start := 0, 0
	for i := 0; i <= len(sizes); i++ {
		if i < len(sizes) {
			switch sizes[i] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if sizes[i] != ',' || depth > 0 {
				continue
			}
		}
		part := strings.TrimSpace(sizes[start:i])
		start = i + 1
		// The length is the last word, or the last function.
		cut, inside := 0, 0
		for j := range part {
			switch part[j] {
			case '(':
				inside++
			case ')':
				inside--
			case ' ', '\t', '\n', '\r', '\f':
				if inside == 0 {
					cut = j + 1
				}
			}
		}
		length, ok := css.ParseLength(part[cut:])
		if !ok || length.Unit == css.UnitAuto || length.Unit == css.UnitNumber && length.Value != 0 {
			continue
		}
		if cond := strings.TrimSpace(part[:cut]); cond != "" && !media(cond) {
			continue
		}
		if v, ok := css.Resolve(length, css.InitialFontSize(), vw); ok && v >= 0 {
			return v
		}
	}
	return vw
}

// pick is the file for a screen with ratio pixels for each CSS pixel, by the
// rule of Chromium: the smallest that is sharp enough, or the one before it if
// that comes closer.
func pick(all []candidate, slot, ratio float64) candidate {
	var sorted []candidate
	for _, c := range all {
		if c.width > 0 {
			c.density = c.width / max(slot, 0.01)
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
	for ; at < len(sorted)-1; at++ {
		here, next := sorted[at].density, sorted[at+1].density
		if next < ratio {
			continue
		}
		if ratio <= 1 && ratio > here || ratio >= math.Sqrt(here*next) {
			at++
		}
		break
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
	inPicture := n.Parent != nil && n.Parent.Tag == "picture"
	src, set := strings.TrimSpace(n.Get("src")), n.Get("srcset")
	key := weak.Make(n)
	if n.Tag != "img" || !inPicture && set == "" {
		delete(p.chosen, key)
		n.Density = 0
		return src
	}
	css.SetViewport(p.viewportW, p.viewportH) // vw is of this page, not of the one styled last
	media := p.screen().Matches
	slot := func(sizes string) float64 {
		if w := p.autoSize(n, sizes); w > 0 {
			return w
		}
		return slotSize(sizes, p.viewportW, media)
	}
	from := func(set, sizes string) candidate {
		all := parseSrcset(set)
		if src != "" {
			usual := true // src is for one pixel in a pixel, if nothing else is
			for _, c := range all {
				usual = usual && c.width == 0 && c.density != 1
			}
			if usual {
				all = append(all, candidate{src: src, density: 1})
			}
		}
		return pick(all, slot(sizes), p.PixelRatio())
	}
	var c candidate
	if inPicture {
		for _, s := range n.Parent.Children {
			if s == n {
				break
			}
			if s.Tag != "source" || s.Get("srcset") == "" {
				continue
			}
			if m := strings.TrimSpace(s.Get("media")); m != "" && !media(m) {
				continue
			}
			typ, _, _ := strings.Cut(strings.ToLower(s.Get("type")), ";")
			if typ = strings.TrimSpace(typ); typ != "" && !imageTypes[typ] {
				continue
			}
			if all := parseSrcset(s.Get("srcset")); len(all) > 0 {
				c = pick(all, slot(s.Get("sizes")), p.PixelRatio())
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
		} else if p.inDocument(n) && p.choosePicture(n) != was {
			p.loadScriptImage(n, false)
		}
	}
}
