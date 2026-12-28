package content

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// refresh is the page that a document goes on to by itself, for its Refresh
// header or <meta http-equiv=refresh>. As in Chromium the time runs from the
// load event, and of several the one with the least time counts, the last of
// those that have the same.
type refresh struct {
	looked bool
	at     time.Time // zero: none is to come
	delay  time.Duration
	url    string
	why    string // the protocol's reason
}

// parseRefresh reads content as Chromium does (ParseHTTPRefresh). to is "" for
// the document's own address.
func parseRefresh(content string) (delay time.Duration, to string, ok bool) {
	const space = " \t\n\f\r"
	s := strings.TrimLeft(content, space)
	i := strings.IndexAny(s, ",;"+space)
	if i < 0 {
		i = len(s)
	}
	num, rest := s[:i], strings.TrimLeft(s[i:], space)
	if strings.Trim(num, "0123456789.") != "" {
		return 0, "", false
	}
	if a := strings.SplitN(num, ".", 3); len(a) == 3 {
		num = a[0] + "." + a[1]
	}
	sec, err := strconv.ParseFloat(num, 64)
	if err != nil || sec > 1<<31/1000 {
		return 0, "", false
	}
	delay = time.Duration(int64(sec)) * time.Second
	if rest != "" && (rest[0] == ',' || rest[0] == ';') {
		rest = strings.TrimLeft(rest[1:], space)
	}
	if len(rest) >= 3 && strings.EqualFold(rest[:3], "url") {
		if after, ok := strings.CutPrefix(strings.TrimLeft(rest[3:], space), "="); ok {
			rest = strings.TrimLeft(after, space)
		}
	}
	if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
		q := rest[:1]
		rest = rest[1:]
		if end := strings.LastIndex(rest, q); end >= 0 {
			rest = rest[:end]
		}
	}
	return delay, strings.TrimSpace(rest), true
}

// goOnByItself has the page go on when it is time to, and returns how long that
// still takes, 0 if it doesn't.
func (p *Page) goOnByItself() time.Duration {
	r := &p.refresh
	if !p.wallClock || p.Runtime != nil && !p.loadEnded {
		return 0
	}
	p.schedulesRefresh()
	if r.at.IsZero() {
		return 0
	}
	if left := time.Until(r.at); left > 0 {
		return left
	}
	r.at = time.Time{}
	p.leadsAnew()
	if at, _, _ := strings.Cut(p.URL, "#"); r.url == at {
		p.PendingReload = true
	} else {
		p.PendingNav, p.PendingNavReplace, p.pendingBy = r.url, r.delay <= time.Second, nil
	}
	p.pendingWhy = r.why
	if p.isTab() {
		p.tellSelf("frameRequestedNavigation", r.why, r.url)
	}
	return 0
}

// schedulesRefresh finds out, once, when the page goes on by itself.
func (p *Page) schedulesRefresh() {
	r := &p.refresh
	if r.looked || !p.wallClock {
		return
	}
	r.looked = true
	if p.lookForRefresh(); !r.at.IsZero() && p.isTab() {
		p.tellFrame(FrameStep{Event: "frameScheduledNavigation", Frame: p.FrameID(), Why: r.why, URL: r.url, Delay: r.delay})
	}
}

func (p *Page) lookForRefresh() {
	if p.noJS && p.opaque {
		return // of a sandbox, where nothing goes by itself
	}
	r, any := &p.refresh, false
	take := func(content string) {
		delay, to, ok := parseRefresh(content)
		if !ok || any && r.delay < delay {
			return
		}
		at, _, _ := strings.Cut(p.URL, "#")
		if to != "" {
			var err error
			if at, err = p.Resolve(to); err != nil {
				return
			}
		}
		if u, err := url.Parse(at); err != nil || u.Scheme == "javascript" {
			return
		}
		any, r.delay, r.url = true, delay, at
	}
	if r.why = "httpHeaderRefresh"; p.arrival.Get("Refresh") == "" {
		r.why = "metaTagRefresh"
	}
	if h := p.arrival.Get("Refresh"); h != "" {
		take(h)
	}
	p.Doc.Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "meta" && strings.EqualFold(n.Get("http-equiv"), "refresh") {
			take(n.Get("content"))
		}
	})
	if any {
		r.at = time.Now().Add(r.delay)
	}
}

// inPlace reports whether a page that a script goes to takes this one's place in
// the history: as in Chromium, until the load event is over, unless the user has
// just done something.
func (p *Page) inPlace() bool { return p.Runtime != nil && !p.loadEnded && !p.active() }
