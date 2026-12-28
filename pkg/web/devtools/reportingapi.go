package devtools

import (
	"fmt"
	"sync"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// The Reporting API view of the Application panel: the reports that wait, which stay
// Queued as Gomium sends none, and the endpoints that a site names for them.

func init() { Join("Network", newReportingAPI) }

type reportingAPI struct {
	s    *Session
	stop func()

	mu   sync.Mutex
	page *content.Page
	told map[string]bool // the reports, by ID
	last string          // the endpoints told
}

func newReportingAPI(s *Session) Part {
	r := &reportingAPI{s: s, page: s.page}
	return Part{
		Commands: Commands{"enableReportingApi": func(c *Call) (any, error) {
			var in struct {
				Enable bool `json:"enable"`
			}
			if err := need(c, "enable"); err != nil {
				return nil, err
			}
			if err := c.Bind(&in); err != nil {
				return nil, err
			}
			if s.page == nil {
				return nil, &Error{Code: internalError, Message: "Internal error"}
			}
			if !in.Enable {
				r.end()
			} else if r.stop == nil {
				r.told = map[string]bool{}
				r.stop = s.page.WatchReports(r.report, r.endpoints)
			}
			return nil, nil
		}},
		Page:  r.shows,
		Close: r.end,
	}
}

func (r *reportingAPI) end() {
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
}

// shows is for a page that has begun before the tab shows it.
func (r *reportingAPI) shows(p *content.Page) {
	r.mu.Lock()
	r.page = p
	r.mu.Unlock()
	if p == nil || r.stop == nil {
		return
	}
	l, origin, endpoints := p.OwnReports()
	r.mu.Lock()
	known := r.last == fmt.Sprint(origin, endpoints) // since the document began
	if len(endpoints) == 0 {
		r.last = ""
	}
	r.mu.Unlock()
	if len(endpoints) > 0 && !known {
		r.endpoints(origin, endpoints)
	}
	for _, one := range l {
		r.report(one)
	}
}

func (r *reportingAPI) report(one content.Report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.page == nil || r.told[one.ID] || !r.page.SeesReport(one) {
		return
	}
	r.told[one.ID] = true
	r.s.Event("Network.reportingApiReportAdded", map[string]any{"report": map[string]any{"id": one.ID, "initiatorUrl": one.URL, "destination": one.Group,
		"type": one.Type, "timestamp": float64(one.Time.UnixMicro()) / 1e6, "depth": 0, "completedAttempts": 0, "body": one.Body, "status": "Queued"}})
}

func (r *reportingAPI) endpoints(origin string, l []fetch.ReportEndpoint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.page == nil || !r.page.SeesEndpoints(origin) {
		return
	}
	r.last = fmt.Sprint(origin, l)
	out := []any{}
	for _, e := range l {
		out = append(out, map[string]any{"url": e.URL, "groupName": e.Group})
	}
	r.s.Event("Network.reportingApiEndpointsChangedForOrigin", map[string]any{"origin": origin, "endpoints": out})
}
