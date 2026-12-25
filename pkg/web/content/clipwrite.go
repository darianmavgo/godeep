package content

import "strings"

// copyOut puts text on the clipboard for a script and reports whether it may.
// By execCommand it may only just after a click or a key. A page of another
// site in a frame needs the frame's allow attribute.
func (p *Page) copyOut(text string, command bool) bool {
	if p.onCopy == nil || command && !p.active() {
		return false
	}
	if !command && p.crossSiteFrame && !strings.Contains(strings.ToLower(p.frameAllow), "clipboard-write") {
		return false
	}
	p.onCopy(text)
	return true
}
