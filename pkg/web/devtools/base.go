package devtools

import (
	"cmp"
	"fmt"
	"net/url"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// What the frontend can't start without: which page there is (Page), and where its
// scripts run (Runtime). Page is whole enough to follow the tab from page to page.

func init() {
	Register("Page", newPages)
	Register("Runtime", newRuntime)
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

type frame struct {
	ID             string `json:"id"`
	LoaderID       string `json:"loaderId"`
	URL            string `json:"url"`
	Domain         string `json:"domainAndRegistry"`
	SecurityOrigin string `json:"securityOrigin"`
	MimeType       string `json:"mimeType"`
	SecureContext  string `json:"secureContextType"`
	CrossOrigin    string `json:"crossOriginIsolatedContextType"`
	GatedAPIs      []any  `json:"gatedAPIFeatures"`
}

func (s *Session) frame() frame {
	f := frame{ID: s.FrameID(), LoaderID: s.LoaderID(), URL: "about:blank", SecurityOrigin: "://", MimeType: "text/html",
		SecureContext: "InsecureScheme", CrossOrigin: "NotIsolated", GatedAPIs: []any{}}
	if s.page == nil {
		return f
	}
	f.URL = cmp.Or(s.page.URL, f.URL)
	if u, err := url.Parse(f.URL); err == nil && u.Host != "" {
		f.SecurityOrigin = fetch.Origin(u)
	}
	if fetch.SecureContext(f.URL) {
		f.SecureContext = "Secure"
	}
	return f
}

type pages struct {
	s  *Session
	on bool
}

func newPages(s *Session) Part {
	p := &pages{s: s}
	return Part{
		Commands: Commands{
			"enable":          func(*Call) (any, error) { p.on = true; return nil, nil },
			"disable":         func(*Call) (any, error) { p.on = false; return nil, nil },
			"getResourceTree": p.tree,
			"getFrameTree":    p.tree,
			"reload":          p.reload,
			"navigate":        p.navigate,
		},
		Page: p.page,
	}
}

func (p *pages) tree(*Call) (any, error) {
	return map[string]any{"frameTree": map[string]any{"frame": p.s.frame(), "resources": []any{}}}, nil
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

var began = time.Now()

// Timestamp is t as the protocol's MonotonicTime.
func Timestamp(t time.Time) float64 { return t.Sub(began).Seconds() + 1 }

func (p *pages) page(shown *content.Page) {
	if !p.on || shown == nil {
		return
	}
	p.s.Event("Page.frameNavigated", map[string]any{"frame": p.s.frame(), "type": "Navigation"})
	// The tab shows a page once it can be seen: its document is there.
	now := map[string]any{"timestamp": Timestamp(time.Now())}
	p.s.Event("Page.domContentEventFired", now)
	p.s.Event("Page.loadEventFired", now)
}

type scripts struct {
	s     *Session
	on    bool
	world int // counts the pages
}

func newRuntime(s *Session) Part {
	r := &scripts{s: s, world: 1}
	return Part{
		Commands: Commands{
			"enable":                  r.enable,
			"disable":                 func(*Call) (any, error) { r.on = false; return nil, nil },
			"runIfWaitingForDebugger": func(*Call) (any, error) { s.Resume(); return nil, nil },
		},
		Page: r.page,
	}
}

func (r *scripts) enable(*Call) (any, error) {
	if !r.on {
		r.on = true
		r.created()
	}
	return nil, nil
}

func (r *scripts) created() {
	if r.s.page == nil {
		return
	}
	f := r.s.frame()
	r.s.Event("Runtime.executionContextCreated", map[string]any{"context": map[string]any{
		"id": r.world, "origin": f.SecurityOrigin, "name": "", "uniqueId": f.LoaderID + "." + fmt.Sprint(r.world),
		"auxData": map[string]any{"isDefault": true, "type": "default", "frameId": f.ID},
	}})
}

func (r *scripts) page(*content.Page) {
	r.world++
	if r.on {
		r.s.Event("Runtime.executionContextsCleared", nil)
		r.created()
	}
}
