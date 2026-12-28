package devtools

import (
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	recording "github.com/darianmavgo/gomium/web/trace"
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
	unlast func() // ends once
}

// once has the document that a reload brings run a script before its own ones: not the
// frames in it, not what comes later, and not one of another site that the server sent it to.
func (p *pages) once(source string) {
	if p.unlast != nil {
		p.unlast()
		p.unlast = nil
	}
	if source == "" || p.s.page == nil {
		return
	}
	was := p.s.page.URL
	var over atomic.Bool
	first := p.s.target.Watch().First(fetch.FirstScript{Source: source, Run: func(rt any) bool {
		at := ""
		if now := p.s.page; now != nil && now.Runtime == rt {
			at = now.URL
		} else if r, ok := rt.(*js.Runtime); ok { // of a frame, or of a page that the client hasn't seen yet
			v, _ := r.EvalAny(`self === top ? location.href : ""`)
			at, _ = v.(string)
		}
		return at == "" || over.Swap(true) || !sameHost(was, at)
	}})
	var mu sync.Mutex
	id := ""
	deaf := p.s.target.Watch().Listen(func(step any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := step.(type) {
		case *fetch.Sent:
			if e.Frame != "" || e.Kind != "document" {
			} else if id == "" {
				id = e.ID
			} else if id != e.ID { // it goes somewhere else
				over.Store(true)
			}
		case *fetch.Ended:
			if e.ID == id && e.Err != nil {
				over.Store(true)
			}
		}
	})
	p.unlast = func() { first(); deaf() }
}

func sameHost(a, b string) bool {
	u, err := url.Parse(a)
	v, err2 := url.Parse(b)
	return err == nil && err2 == nil && u.Scheme == v.Scheme && u.Host == v.Host
}

func newPages(s *Session) Part {
	p := &pages{s: s, frames: &followed{s: s, shown: s.page}}
	s.follow = p.frames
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
		},
		Page:  p.frames.page,
		Close: func() { p.close(); p.once("") },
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
	if _, frame := p.s.target.(inspected); frame {
		return nil, &Error{Code: serverError, Message: "Command can only be executed on top-level targets"}
	}
	var in struct {
		IgnoreCache bool    `json:"ignoreCache"`
		Script      string  `json:"scriptToEvaluateOnLoad"`
		Loader      *string `json:"loaderId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Loader != nil && *in.Loader != p.s.LoaderID() {
		return nil, &Error{Code: invalidParams, Message: "Reload was discarded because the page already navigated"}
	}
	p.once(in.Script)
	if in.IgnoreCache {
		p.s.page.AskIconAgain()
	}
	if p.s.page != nil {
		p.s.leaving.Load().begins(p.s.page.URL)
	}
	p.s.target.Reload(in.IgnoreCache)
	return nil, nil
}

// Timestamp is t as the protocol's MonotonicTime.
func Timestamp(t time.Time) float64 { return recording.Seconds(t) }
