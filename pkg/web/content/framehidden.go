package content

import (
	"net/url"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// A page can say of a frame that nothing plays in it while the frame can't be
// seen: allow="media-playback-while-not-visible 'none'". One that is only
// scrolled away counts as seen.

// quietAway reports whether that is so for the document of f in n, or for p
// itself, and so for what is in it.
func (p *Page) quietAway(n *dom.Node, f *frame) bool {
	return p.quiet || !allows(n.Get("allow"), "media-playback-while-not-visible", p.origin, f.src.origin, true)
}

// allows reports whether the allow attribute of a page's frame gives its
// document a feature; without is what it has if the attribute doesn't say.
func allows(attr, feature, page, frame string, without bool) bool {
	for _, d := range strings.Split(attr, ";") {
		words := strings.Fields(d)
		if len(words) == 0 || !strings.EqualFold(words[0], feature) {
			continue
		}
		if len(words) == 1 {
			return true
		}
		for _, w := range words[1:] {
			switch strings.ToLower(w) {
			case "*", "'src'":
				return true
			case "'none'":
				return false
			case "'self'":
				if frame == page {
					return true
				}
			default:
				if at, err := url.Parse(w); err == nil && at.Host != "" && fetch.Origin(at) == frame {
					return true
				}
			}
		}
		return false
	}
	return without
}

// frameAway reports whether nothing of what is in n can be seen, wherever the
// page is scrolled.
func (p *Page) frameAway(n *dom.Node) bool {
	if p.away {
		return true
	}
	if p.lastBox == nil {
		return false // not known yet
	}
	w, h := p.frameSize(n)
	st := p.Styles[n]
	return w <= 0 || h <= 0 || st != nil && st.Visibility == "hidden"
}

// setUnshown tells a frame's page whether its frame has no box. Chromium lays such
// a page out for no one, so the pictures of its styles and its fonts are loaded once
// it has one.
func (p *Page) setUnshown(unshown bool) {
	if p.unshownFrame == unshown {
		return
	}
	p.unshownFrame = unshown
	for n, f := range p.frames {
		if f.page != nil {
			f.page.setUnshown(p.isUnshown(n))
		}
	}
	if !unshown {
		p.loadStyleImages(nil)
		p.loadWebFonts()
	}
}

// setAway tells a frame's page whether it can be seen. What plays in it then
// stops, if it has to.
func (p *Page) setAway(away bool) {
	if p.away == away {
		return
	}
	p.away = away
	if h := p.mediaEls; away && p.quiet && h != nil {
		p.Runtime.Post(func() { p.fireMedia(h, 0, "@away", "") })
	}
	for n, f := range p.frames {
		if f.page != nil {
			f.page.setAway(p.frameAway(n))
		}
	}
}
