package devtools

import (
	"fmt"
	"net/url"
	"time"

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
}

func newPages(s *Session) Part {
	p := &pages{s: s, frames: &followed{s: s, shown: s.page}}
	return Part{
		Commands: Commands{
			"enable": func(*Call) (any, error) {
				if p.stop == nil {
					p.stop = p.frames.listen()
				}
				return nil, nil
			},
			"disable":      func(*Call) (any, error) { p.close(); return nil, nil },
			"getFrameTree": p.tree,
			"reload":       p.reload,
			"navigate":     p.navigate,
		},
		Page:  p.frames.page,
		Close: p.close,
	}
}

func (p *pages) close() {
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
		IgnoreCache bool `json:"ignoreCache"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p.s.target.Reload(in.IgnoreCache)
	return nil, nil
}

func (p *pages) navigate(c *Call) (any, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if u, err := url.Parse(in.URL); err != nil || u.Scheme == "" {
		return nil, &Error{Code: serverError, Message: "Cannot navigate to invalid URL"}
	}
	p.s.target.Navigate(in.URL)
	return map[string]any{"frameId": p.s.FrameID()}, nil
}

// Timestamp is t as the protocol's MonotonicTime.
func Timestamp(t time.Time) float64 { return recording.Seconds(t) }
