package gomiumgio

import (
	"image"
	"image/color"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/fetch"
)

// chip is what is before an address: an icon, and in words what one should know
// of the page (chrome/browser/ui/views/location_bar/location_icon_state_helper.cc
// and components/security_state/core/security_state.cc).
type chip struct {
	icon, says string
	danger     bool
}

const (
	unsafeChip = "Not secure"
	ownChip    = "Gomium"
	fileChip   = "File"
)

// chipOf is the chip for the page at address, whose load ended with err.
func chipOf(address string, err error) chip {
	if address == "" || isHomeURL(address) {
		return chip{icon: "search"}
	}
	if isBuiltInURL(address) {
		return chip{icon: "product", says: ownChip}
	}
	at, source := strings.CutPrefix(address, "view-source:")
	scheme := fetch.SchemeOf(at)
	switch {
	case fetch.CertErrorCode(err) != "":
		return chip{"dangerous", unsafeChip, true}
	case scheme == "file":
		return chip{icon: "omniinfo", says: fileChip}
	case err != nil: // the page that says so is the browser's own
	case scheme == "data", isOpen(strings.TrimPrefix(at, "blob:")):
		return chip{icon: "warning", says: unsafeChip}
	case scheme == "https" && !source:
		return chip{icon: "pageinfo"}
	}
	return chip{icon: "omniinfo"}
}

// isOpen reports whether others can read and change what comes from an address:
// it is http: and not of this machine (network::IsUrlPotentiallyTrustworthy).
func isOpen(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.IsLoopback()
	}
	return host != "localhost" && !strings.HasSuffix(host, ".localhost")
}

// siteChip draws the chip in the address field, which is high, and returns where
// it ends. A click on it opens the list of what the site may use.
func (w *Tab) siteChip(gtx layout.Context, high int) int {
	// Before they are drawn, which takes their clicks.
	if i := &w.info; (i.btn.Clicked(gtx) || i.sign.Clicked(gtx)) && !i.open && gtx.Now.Sub(i.shut) > 300*time.Millisecond {
		w.showInfo()
	}
	c := chip{icon: "search"}
	if !w.typed {
		err := w.err
		if w.loading && !w.live { // that was the page before
			err = nil
		}
		c = chipOf(w.currentURL(), err)
	}
	d, x := gtx.Dp(24), gtx.Dp(5)
	r := image.Rect(x, (high-d)/2, x+d, (high-d)/2+d)
	icon, ink := w.pal.icon, w.pal.ink
	left, right := gtx.Dp(4), gtx.Dp(8)
	if c.danger {
		icon = w.pal.danger()
		ink, left, right = icon, gtx.Dp(6), gtx.Dp(10)
	}
	if c.says != "" {
		r.Max.X = r.Min.X + left + gtx.Dp(20) + w.win.labelWidth(gtx, c.says, 12) + right
	}
	func() {
		defer op.Offset(r.Min).Push(gtx.Ops).Pop()
		rrect(gtx, r.Size(), d/2, w.pal.chip)
	}()
	if c.icon != "search" {
		w.win.iconButton(gtx, &w.info.btn, r, "", 16, d/2, color.NRGBA{}, icon, true)
		w.win.hint(&w.info.btn, "View site information")
	}
	drawIcon(gtx, c.icon, image.Pt(r.Min.X+left+gtx.Dp(8), high/2), gtx.Dp(16), icon)
	if c.says != "" {
		w.win.labelMid(gtx, c.says, 12, ink, image.Rect(r.Min.X+left+gtx.Dp(20), r.Min.Y, r.Max.X, r.Max.Y))
	}
	return r.Max.X
}

// danger is Chromium's color for what is wrong (ui::kColorSysError).
func (p palette) danger() color.NRGBA {
	if p.light {
		return rgb(0xb3261e)
	}
	return rgb(0xf2b8b5)
}

// connection is what the list under the chip says of the way to the page, as
// Chromium's page info: an icon, a line, and what follows from it.
func connection(address string, err error) (icon, says, more string) {
	scheme := fetch.SchemeOf(address)
	switch {
	case isBuiltInURL(address):
		return "product", "You're viewing a secure Gomium page", ""
	case scheme == "file":
		return "omniinfo", "You're viewing a local or shared file", ""
	case scheme == "view-source":
		return "omniinfo", "You're viewing the source of a web page", ""
	case scheme == "https" && err == nil:
		return "lock", "Connection is secure", ""
	}
	icon = "warning"
	if fetch.CertErrorCode(err) != "" {
		icon = "dangerous"
	}
	return icon, "Your connection to this site is not secure", "You should not enter any sensitive information on this site (for example, passwords or credit cards), because it could be stolen by attackers."
}
