package devtools

import (
	"cmp"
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

type frame struct {
	ID             string `json:"id"`
	LoaderID       string `json:"loaderId"`
	URL            string `json:"url"`
	Domain         string `json:"domainAndRegistry"`
	SecurityOrigin string `json:"securityOrigin"`
	OriginDetails  struct {
		Local bool `json:"isLocalhost"`
	} `json:"securityOriginDetails"`
	MimeType string `json:"mimeType"`
	AdStatus struct {
		Type string `json:"adFrameType"`
	} `json:"adFrameStatus"`
	SecureContext string `json:"secureContextType"`
	CrossOrigin   string `json:"crossOriginIsolatedContextType"`
	GatedAPIs     []any  `json:"gatedAPIFeatures"`
}

func (s *Session) frame() frame {
	f := frame{ID: s.FrameID(), LoaderID: s.LoaderID(), URL: "about:blank", SecurityOrigin: "://", MimeType: "text/html",
		SecureContext: "InsecureScheme", CrossOrigin: "NotIsolated", GatedAPIs: []any{}}
	f.AdStatus.Type = "none"
	if s.page == nil {
		return f
	}
	f.URL = cmp.Or(s.page.URL, f.URL)
	if u, err := url.Parse(f.URL); err == nil && u.Scheme == "file" {
		f.SecurityOrigin = "file://"
	} else if err == nil && u.Host != "" {
		f.SecurityOrigin = fetch.Origin(u)
		f.Domain = domainAndRegistry(u)
		f.OriginDetails.Local = u.Scheme == "http" && fetch.Trustworthy(u) || u.Scheme == "https" && fetch.Trustworthy(&url.URL{Scheme: "http", Host: u.Host})
	}
	if fetch.SecureContext(f.URL) {
		f.SecureContext = "Secure"
		if f.OriginDetails.Local {
			f.SecureContext = "SecureLocalhost"
		}
	}
	if s.page.Isolated() {
		f.CrossOrigin, f.GatedAPIs = "Isolated", []any{"SharedArrayBuffers", "SharedArrayBuffersTransferAllowed"}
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
			"enable":       func(*Call) (any, error) { p.on = true; return nil, nil },
			"disable":      func(*Call) (any, error) { p.on = false; return nil, nil },
			"getFrameTree": p.tree,
			"reload":       p.reload,
			"navigate":     p.navigate,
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

// Timestamp is t as the protocol's MonotonicTime.
func Timestamp(t time.Time) float64 { return recording.Seconds(t) }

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
