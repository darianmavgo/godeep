package gomiumgio

import (
	"image"
	"image/color"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"golang.org/x/net/publicsuffix"
)

// The address of the link under the mouse, in the corner of the page
// (chrome/browser/ui/views/status_bubble_views.cc).

const (
	statusShow   = 80 * time.Millisecond   // kShowDelay
	statusHide   = 250 * time.Millisecond  // kHideDelay
	statusFadeIn = 120 * time.Millisecond  // kShowFadeDuration
	statusFade   = 200 * time.Millisecond  // kHideFadeDuration
	statusWiden  = 1600 * time.Millisecond // kExpandHoverDelayMS
	statusH      = unit.Dp(22)
	statusPad    = unit.Dp(5) // kTextHorizPadding
	statusAway   = unit.Dp(20)
	statusSize   = unit.Sp(13)
)

// statusBubble is a tab's.
type statusBubble struct {
	url    string
	begun  time.Time // when the mouse came upon a link; zero: nothing is shown
	left   time.Time // when it left the last one; zero: it hasn't
	widens time.Time
	text   string // of url, in room
	of     string
	room   int
}

// alpha is how much of the bubble is seen, and when that changes next (zero: at
// once, if moving).
func (s *statusBubble) alpha(now time.Time) (a float64, next time.Time, moving bool) {
	if !s.left.IsZero() {
		at := now.Sub(s.left) - statusHide
		switch {
		case at < 0:
			return 1, s.left.Add(statusHide), false
		case at < statusFade:
			return 1 - float64(at)/float64(statusFade), time.Time{}, true
		}
		return 0, time.Time{}, false
	}
	at := now.Sub(s.begun) - statusShow
	switch {
	case at < 0:
		return 0, s.begun.Add(statusShow), false
	case at < statusFadeIn:
		return float64(at) / float64(statusFadeIn), time.Time{}, true
	}
	if now.Before(s.widens) {
		return 1, s.widens, false
	}
	return 1, time.Time{}, false
}

// hear is told what link is under the mouse now.
func (s *statusBubble) hear(now time.Time, link string) {
	switch {
	case link != "":
		if s.begun.IsZero() {
			s.begun, s.widens = now, now.Add(statusWiden)
		} else if !s.left.IsZero() { // it is there still
			s.begun = now.Add(-statusShow - statusFadeIn)
			if now.Sub(s.left) > statusHide {
				s.widens = now.Add(statusWiden)
			}
		} else if link != s.url && now.Before(s.widens) {
			s.widens = now.Add(statusWiden)
		}
		s.url, s.left = link, time.Time{}
	case s.begun.IsZero():
	case s.left.IsZero():
		if now.Sub(s.begun) < statusShow { // it wasn't there yet
			*s = statusBubble{}
			return
		}
		s.left = now
	case now.Sub(s.left) >= statusHide+statusFade:
		*s = statusBubble{}
	}
}

func (w *Tab) statusBubble(gtx layout.Context, size image.Point) {
	s := &w.status
	s.hear(gtx.Now, w.hover)
	if s.begun.IsZero() || size.X < gtx.Dp(80) {
		return
	}
	alpha, next, moving := s.alpha(gtx.Now)
	if moving {
		gtx.Execute(op.InvalidateCmd{})
	} else if !next.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: next})
	}
	if alpha == 0 {
		return
	}
	// A third of the window, and all of it once the mouse has rested.
	pad, line := gtx.Dp(statusPad), 1
	room := size.X/3 - 2*pad - line
	if !gtx.Now.Before(s.widens) {
		room = size.X - 2*pad - line - gtx.Dp(15)
	}
	if s.of != s.url || s.room != room {
		s.of, s.room = s.url, room
		s.text = elideURL(s.url, room, func(t string) int { return w.win.labelWidth(gtx, t, statusSize) })
	}
	box := image.Pt(w.win.labelWidth(gtx, s.text, statusSize)+2*pad+line, gtx.Dp(statusH)+line)

	// It goes to the other side where the mouse is near. (Chromium's can also go
	// below the window; what is below a Gio window can't be drawn.)
	at := image.Pt(0, size.Y-box.Y)
	mouse, far := w.web.mouse.at.Round(), gtx.Dp(statusAway)
	right := w.web.mouse.in && mouse.Y > at.Y-far && mouse.X < box.X+far
	if right {
		at.X = size.X - box.X
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	fade := paint.PushOpacity(gtx.Ops, float32(alpha))
	defer fade.Pop()
	r := gtx.Dp(4)
	corner := func(box image.Rectangle, col color.NRGBA) {
		shape := clip.RRect{Rect: box, NE: r}
		if right {
			shape.NE, shape.NW = 0, r
		}
		paint.FillShape(gtx.Ops, col, shape.Op(gtx.Ops))
	}
	corner(image.Rectangle{Max: box}, color.NRGBA{A: 0x1e})
	in, x := image.Rect(0, line, box.X-line, box.Y), pad
	if right {
		in, x = in.Add(image.Pt(line, 0)), pad+line
	}
	corner(in, w.pal.strip)
	w.win.labelMid(gtx, s.text, statusSize, w.pal.dim, image.Rect(x, line, box.X, box.Y))
}

// shownURL is link as people read it (url_formatter::FormatUrl with
// kFormatUrlOmitDefaults): without a name and password, without http:// and the
// slash after a bare host, and with the letters that are escaped in it.
func shownURL(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return plainLetters(link)
	}
	scheme, rest, ok := strings.Cut(link, "://")
	if !ok {
		return plainLetters(link)
	}
	n := strings.IndexAny(rest, "/?#")
	if n < 0 {
		n = len(rest)
	}
	host, path := rest[:n], rest[n:]
	host = host[strings.LastIndexByte(host, '@')+1:]
	if path == "/" && (scheme == "http" || scheme == "https") {
		path = ""
	}
	if scheme == "http" && !strings.HasPrefix(host, "ftp.") {
		return host + plainLetters(path)
	}
	return scheme + "://" + host + plainLetters(path)
}

// plainLetters is s without the escapes that can be read as what they stand for
// without a doubt (base::UnescapeRule::SPACES).
func plainLetters(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	hex := func(i int) (byte, bool) {
		if i+2 >= len(s) || s[i] != '%' {
			return 0, false
		}
		b, err := url.PathUnescape(s[i : i+3])
		if err != nil {
			return 0, false
		}
		return b[0], true
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		var raw []byte
		for j := i; len(raw) < utf8.UTFMax; j += 3 {
			b, ok := hex(j)
			if !ok {
				break
			}
			raw = append(raw, b)
			if utf8.FullRune(raw) {
				break
			}
		}
		c, n := utf8.DecodeRune(raw)
		if n > 0 && !(c == utf8.RuneError && n == 1) && readable(c) {
			out.WriteRune(c)
			i += 3 * n
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func readable(c rune) bool {
	switch {
	case c < 0x80:
		return strings.ContainsRune(` "-<>_~`, c) || '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'z'
	case c == 0x1f50f, c == 0x1f510, c == 0x1f512, c == 0x1f513: // locks, as the browser's own
		return false
	}
	return unicode.IsGraphic(c) && !unicode.IsSpace(c)
}

// elideURL is link as shownURL, shortened to room if it is wider
// (url_formatter::ElideUrl): first the scheme goes, then folders from the last
// one on, then the part of the host before the site.
func elideURL(link string, room int, width func(string) int) string {
	s := shownURL(link)
	if room <= 0 || width(s) <= room {
		return s
	}
	tail := func(s string) string {
		if width(s) <= room {
			return s
		}
		r := []rune(s)
		lo, hi := 0, len(r) // r[:lo] fits, r[:hi] doesn't
		for lo+1 < hi {
			if mid := (lo + hi) / 2; width(string(r[:mid])+"…") <= room {
				lo = mid
			} else {
				hi = mid
			}
		}
		return strings.TrimRight(string(r[:lo]), " ") + "…"
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return tail(s)
	}
	_, after, ok := strings.Cut(s, "://")
	if !ok {
		after = s
	}
	n := strings.IndexAny(after, "/?#")
	if n < 0 {
		n = len(after)
	}
	host, rest := after[:n], after[n:]
	path, _, _ := strings.Cut(rest, "#")
	path, query, asks := strings.Cut(path, "?")
	if width(strings.TrimSuffix(s, rest)+path) <= room {
		return tail(s)
	}
	if width(host+rest) <= room {
		return host + rest
	}
	if asks {
		query = "?" + query
		if width(host+rest)-width(query) <= room {
			return tail(host + rest)
		}
	}
	parts := strings.Split(path, "/")
	count := len(parts)
	file := parts[count-1]
	if file == "" && count > 1 {
		file = parts[count-2] + "/"
	}
	short := func(host string) string {
		best := ""
		lo, hi := 0, count
		for lo != hi-1 {
			mid := (lo + hi) / 2
			if t := foldedPath(host, parts, file, mid); width(t) <= room {
				lo, best = mid, t
			} else {
				hi = mid
			}
		}
		if lo == 0 {
			return ""
		}
		return tail(best + query)
	}
	if t := short(host); t != "" {
		return t
	}
	site := host
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(name); err == nil && net.ParseIP(name) == nil {
		if before := strings.TrimSuffix(name, d); width(before) > width("…") {
			site = "…" + strings.TrimPrefix(host, before)
			if t := short(site); t != "" {
				return t
			}
		}
	}
	if width(site)+width("…/")+width("…")+width("UV") < room {
		return tail(foldedPath(site, parts, file, 1))
	}
	return tail(site + path)
}

// foldedPath is the first n parts of a path and its file, with an ellipsis for
// what is between them (BuildPathFromComponents).
func foldedPath(host string, parts []string, file string, n int) string {
	folded := "…/"
	if n == len(parts)-1 {
		folded = ""
	}
	return host + strings.Join(parts[:n], "/") + "/" + folded + file
}
