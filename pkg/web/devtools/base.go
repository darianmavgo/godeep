package devtools

import (
	"fmt"
	"net/url"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	recording "godeep/pkg/web/trace"
)

// Which page there is (Page), as far as the frontend can't start without it and to
// follow the tab from page to page.

func init() {
	Register("Page", newPages)
}

// FrameID names the main frame of a tab. It stays the same from page to page.
func (s *Session) FrameID() string {
	if t, ok := s.target.(interface{ ID() string }); ok {
		return t.ID()
	}
	return fmt.Sprintf("%p", s.target)
}

// LoaderID names the page shown: another document has another one. Requests of a
// page have it in Network's events, and the document's own request has it as its id.
func (s *Session) LoaderID() string {
	if s.page != nil && s.page.Request() != "" {
		return s.page.Request()
	}
	return fmt.Sprintf("%p", s.page)
}

type pages struct {
	s      *Session
	frames *followed
	stop   func() // while it is enabled
	once   oneLoad
}

// oneLoad is a script for the document that a reload brings, of that origin.
type oneLoad struct {
	stop   func()
	origin string
	came   bool
}

func (o *oneLoad) end() {
	if o.stop != nil {
		o.stop()
	}
	*o = oneLoad{}
}

// page is told that the tab has p.
func (o *oneLoad) page(p *content.Page) {
	if o.stop == nil || p == nil {
		return
	}
	if o.came || originAt(p.URL) != o.origin {
		o.end()
	}
	o.came = true
}

func originAt(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return address
	}
	return fetch.Origin(u)
}

func newPages(s *Session) Part {
	p := &pages{s: s, frames: &followed{s: s, shown: s.page}}
	s.follow = p.frames
	return Part{
		Commands: Commands{
			"enable": func(*Call) (any, error) {
				if p.stop == nil {
					p.stop = p.frames.listen()
					if p.s.listens != nil {
						p.s.listens()
					}
				}
				return nil, nil
			},
			"disable":      func(*Call) (any, error) { p.close(); return nil, nil },
			"getFrameTree": p.tree,
			"reload":       p.reload,
		},
		Page: func(now *content.Page) {
			p.once.page(now)
			p.frames.page(now)
		},
		Close: p.close,
	}
}

func (p *pages) close() {
	p.once.end()
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
}

func (p *pages) tree(*Call) (any, error) {
	return map[string]any{"frameTree": p.s.frameTree(nil)}, nil
}

func (p *pages) reload(c *Call) (any, error) {
	var in struct {
		IgnoreCache bool    `json:"ignoreCache"`
		Script      string  `json:"scriptToEvaluateOnLoad"`
		Loader      *string `json:"loaderId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Loader != nil && *in.Loader != p.s.LoaderID() {
		return nil, invalid("Reload was discarded because the page already navigated")
	}
	p.once.end()
	if in.Script != "" && p.s.page != nil {
		p.once = oneLoad{stop: p.s.target.Watch().First(fetch.FirstScript{Source: in.Script}), origin: originAt(p.s.page.URL)}
	}
	if in.IgnoreCache {
		p.s.page.AskIconAgain()
	}
	if p.s.listens != nil {
		p.s.listens()
	}
	p.s.awaits(false)
	p.s.target.Reload(in.IgnoreCache)
	return nil, nil
}

// Timestamp is t as the protocol's MonotonicTime.
func Timestamp(t time.Time) float64 { return recording.Seconds(t) }
