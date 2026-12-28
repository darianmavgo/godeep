package content

import (
	"strconv"
	"strings"
)

// What the developer tools get to know of links and scripts that open a tab or a window.

// Opening is a window that a page asks for, of a FrameStep "windowOpen".
type Opening struct {
	Name     string
	Features []string // see windowFeatures
	Used     bool     // the person has just done something in the page
}

// OpensElsewhere is where Chromium opens a link that is clicked with h held, or with the
// middle button: "newWindow", "newTab", or "" for the tab that it's in.
func (h Held) OpensElsewhere(middle bool) string {
	switch {
	case middle, h.Ctrl, h.Meta:
		return "newTab"
	case h.Shift:
		return "newWindow"
	}
	return ""
}

// tellElsewhere tells that a click on a link has the browser open to elsewhere.
func (p *Page) tellElsewhere(to string, middle bool) {
	if where := p.Held.OpensElsewhere(middle); where != "" {
		p.tellFrame(FrameStep{Event: "frameRequestedNavigation", Frame: p.FrameID(), Why: "anchorClick", URL: to, Where: where})
	}
}

// tellOpens tells that p asks for a window.
func (p *Page) tellOpens(to, name string, features []string) {
	if to == "" {
		to = "about:blank"
	} else if at, err := p.Resolve(to); err == nil {
		to = at
	}
	p.tellFrame(FrameStep{Event: "windowOpen", Frame: p.FrameID(), URL: to, Opens: &Opening{Name: name, Features: features, Used: p.active()}})
}

// OpenApart opens what a click on a link led to in a tab of its own.
func (p *Page) OpenApart(res ClickResult) {
	if p.win != nil {
		p.win.ws.ask(WindowAsk{Do: WindowOpen, Window: p.win.ws.New(), URL: res.Navigate, From: res.From})
	}
}

// windowFeatures are those that the third argument of window.open asks for, as Chromium's
// developer tools name them (ParseWindowFeatures, GetEnabledWindowFeatures).
func windowFeatures(s string) []string {
	// A key's value follows any number of separators with a "=" among them.
	gap := func(r rune) bool { return strings.ContainsRune(" \t\n\r\f", r) }
	size := map[string]string{}
	on := map[string]bool{"menubar": true, "toolbar": true, "status": true, "scrollbars": true, "resizable": true}
	bars, popup := true, ""
	for _, f := range tokens(strings.ToLower(s), gap) {
		k, v := f[0], f[1]
		n := 1
		if v != "" && v != "yes" && v != "true" {
			n = leadingInt(v)
		}
		if bars && k != "noopener" && k != "noreferrer" {
			bars = false
			on["menubar"], on["toolbar"], on["status"], on["scrollbars"] = false, false, false, false
		}
		switch k {
		case "left", "screenx":
			size["left"] = strconv.Itoa(n)
		case "top", "screeny":
			size["top"] = strconv.Itoa(n)
		case "width", "innerwidth":
			size["width"] = strconv.Itoa(n)
		case "height", "innerheight":
			size["height"] = strconv.Itoa(n)
		case "popup":
			popup = "no"
			if n != 0 {
				popup = "yes"
			}
		case "toolbar", "location":
			on["toolbar"] = on["toolbar"] || n != 0
		case "menubar", "status", "scrollbars", "resizable", "noopener", "noreferrer":
			on[k] = n != 0
		case "background", "persistent":
			on[k] = true
		}
	}
	var out []string
	for _, k := range []string{"left", "top", "width", "height"} {
		if v, ok := size[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	if popup == "no" || popup == "" && on["toolbar"] && on["menubar"] && on["scrollbars"] && on["status"] && on["resizable"] {
		out = append(out, "menubar", "toolbar", "status", "scrollbars")
	}
	on["noopener"] = on["noopener"] || on["noreferrer"]
	for _, k := range []string{"resizable", "noopener", "background", "persistent"} {
		if on[k] {
			out = append(out, k)
		}
	}
	return out
}

// tokens are the keys of features with their values.
func tokens(s string, gap func(rune) bool) (out [][2]string) {
	apart := func(r rune) bool { return r == '=' || r == ',' || gap(r) }
	word := func() (w string) {
		i := strings.IndexFunc(s, apart)
		if i < 0 {
			i = len(s)
		}
		w, s = s[:i], s[i:]
		return w
	}
	for {
		if s = strings.TrimLeftFunc(s, apart); s == "" {
			return out
		}
		f := [2]string{word()}
		if s = strings.TrimLeftFunc(s, gap); strings.HasPrefix(s, "=") {
			s = strings.TrimLeftFunc(s, func(r rune) bool { return r != ',' && apart(r) })
			f[1] = word()
		}
		out = append(out, f)
	}
}

// leadingInt is the number that s begins with, or 0.
func leadingInt(s string) int {
	i := 0
	if s != "" && (s[0] == '-' || s[0] == '+') {
		i = 1
	}
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.ParseInt(s[:i], 10, 32)
	if err != nil {
		return 0
	}
	return int(n)
}

// Popup reports whether Chromium would have w as a small window beside the one that opened it.
func (w *Window) Popup() bool { return w.popup }
