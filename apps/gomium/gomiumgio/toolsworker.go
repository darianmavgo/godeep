package gomiumgio

import (
	"slices"
	"time"

	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/content"
)

// Developer tools for a worker, which has no tab: they have a window of their own, as in
// Chromium. Here they belong to a tab that has no page and isn't in the strip, and close with
// the browser window that they were opened from.

// inspectWorker opens the tools for i, or brings them to the front.
func (w *Window) inspectWorker(i *content.Inspected) {
	if w.opt.OpenTools == nil {
		w.tab().showActionToast("There are no windows for developer tools here", 4*time.Second)
		return
	}
	for _, c := range w.aside {
		if c.worker == i && c.tools != nil {
			c.tools.raise()
			return
		}
	}
	c := newTab(w, w.windows.NewAside())
	c.worker = i
	w.aside = append(w.aside, c)
	c.openTools("", nil)
	i.Ends(func() { c.soon(c.ctx, func() { c.do(func() { c.closeTools(false) }) }) })
}

// serveAside is what a frame does for those tools.
func (w *Window) serveAside(gtx layout.Context) {
	for _, c := range slices.Clone(w.aside) {
		c.do(func() { c.unseenTools(gtx) })
		if c.tools == nil && len(c.parting) == 0 {
			c.do(c.close)
			w.aside = slices.DeleteFunc(w.aside, func(o *Tab) bool { return o == c })
		}
	}
}
