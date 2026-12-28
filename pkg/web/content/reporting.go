package content

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/fetch"
)

// The reports that documents ask for (the Reporting API), kept for the developer tools as
// in Chromium 162: what a Content-Security-Policy with report-to has refused, and the
// endpoints that the header Reporting-Endpoints names. Gomium doesn't send reports, so
// they wait until they are too old, and scripts see none.

// As in Chromium: reporting_policy.h.
const (
	reportsAtMost = 100
	reportsFor    = 15 * time.Minute
)

// Report is one that waits.
type Report struct {
	ID    string
	URL   string // of the document
	Group string // of endpoints
	Type  string // csp-violation
	Time  time.Time
	Body  map[string]any
	of    *reportsOf
}

// reportsOf stands for a document, with its endpoints.
type reportsOf struct {
	origin    string
	endpoints []fetch.ReportEndpoint
	said      map[string]bool // what has been reported: twice the same is one report
}

type reportLog struct {
	mu    sync.Mutex
	kept  []Report
	docs  []*reportsOf // those with endpoints, the newest last
	watch []*reportWatcher
}

type reportWatcher struct {
	report    func(Report)
	endpoints func(origin string, l []fetch.ReportEndpoint)
}

// beginReports is for a new document that came from u with opt.
func (p *Page) beginReports(opt *Options, u *url.URL) {
	p.reports = &reportsOf{said: map[string]bool{}}
	if u == nil || p.opaque {
		return
	}
	l := fetch.ReportEndpoints(opt.Header, u)
	if len(l) == 0 {
		return
	}
	p.reports.origin, p.reports.endpoints = fetch.Origin(u), l
	log := &p.swHub().reports
	log.mu.Lock()
	defer log.mu.Unlock()
	log.docs = append(log.docs, p.reports)
	l = log.of(p.reports.origin)
	for _, w := range log.watch {
		w.endpoints(p.reports.origin, l)
	}
}

// leaves is for a document that is closed.
func (l *reportLog) leaves(d *reportsOf) {
	if d != nil && len(d.endpoints) > 0 {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.docs = slices.DeleteFunc(l.docs, func(o *reportsOf) bool { return o == d })
	}
}

// of is the endpoints of an origin's documents, one for each group. It is called with mu held.
func (l *reportLog) of(origin string) (out []fetch.ReportEndpoint) {
	for _, d := range slices.Backward(l.docs) {
		if d.origin != origin {
			continue
		}
		for _, e := range d.endpoints {
			if !slices.ContainsFunc(out, func(o fetch.ReportEndpoint) bool { return o.Group == e.Group }) {
				out = append(out, e)
			}
		}
	}
	return out
}

// WatchReports tells of the reports and the endpoints that there are in p's profile, and
// from then on of new ones, until stop is called. The functions may be called on any
// goroutine, must return at once and may not ask for anything of this file but SeesReport
// and SeesEndpoints.
func (p *Page) WatchReports(report func(Report), endpoints func(origin string, l []fetch.ReportEndpoint)) (stop func()) {
	l := &p.swHub().reports
	l.mu.Lock()
	defer l.mu.Unlock()
	l.age()
	for _, r := range l.kept {
		report(r)
	}
	var origins []string
	for _, d := range l.docs {
		if !slices.Contains(origins, d.origin) {
			origins = append(origins, d.origin)
		}
	}
	slices.Sort(origins)
	for _, o := range origins {
		endpoints(o, l.of(o))
	}
	w := &reportWatcher{report, endpoints}
	l.watch = append(l.watch, w)
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.watch = slices.DeleteFunc(l.watch, func(o *reportWatcher) bool { return o == w })
	}
}

// OwnReports gives the reports of p itself, and the endpoints of its origin if it has named any.
func (p *Page) OwnReports() (l []Report, origin string, endpoints []fetch.ReportEndpoint) {
	log := &p.swHub().reports
	log.mu.Lock()
	defer log.mu.Unlock()
	log.age()
	for _, r := range log.kept {
		if r.of == p.reports {
			l = append(l, r)
		}
	}
	if p.reports != nil && len(p.reports.endpoints) > 0 {
		origin, endpoints = p.reports.origin, log.of(p.reports.origin)
	}
	return l, origin, endpoints
}

// SeesReport reports whether the tools of p show r: it has to be of p's address, whichever
// document there it is from. Any goroutine may call it.
func (p *Page) SeesReport(r Report) bool {
	u := p.docSeen().url
	return u != nil && u.String() == r.URL
}

// SeesEndpoints is that for the endpoints of an origin.
func (p *Page) SeesEndpoints(origin string) bool {
	u := p.docSeen().url
	return u != nil && fetch.Origin(u) == origin
}

// age drops the reports that are too old. It is called with mu held.
func (l *reportLog) age() {
	l.kept = slices.DeleteFunc(l.kept, func(r Report) bool { return time.Since(r.Time) > reportsFor })
}

// reportViolation keeps the report of v, if its policy asks for one.
func (p *Page) reportViolation(v *fetch.Violation) {
	at := p.docSeen().url
	if v.To == "" || p.reports == nil || at == nil || at.Scheme != "http" && at.Scheme != "https" {
		return
	}
	u := *at
	u.User, u.Fragment, u.RawFragment = nil, "", ""
	body := map[string]any{"documentURL": u.String(), "referrer": p.referrer, "blockedURL": v.Blocked, "effectiveDirective": v.Directive,
		"originalPolicy": v.Policy, "sample": v.Sample, "disposition": "enforce", "statusCode": p.statusCode()}
	if v.ReportOnly {
		body["disposition"] = "report"
	}
	if v.Line > 0 {
		body["sourceFile"], body["lineNumber"] = reportedFile(v.File), v.Line
		if v.Col > 0 {
			body["columnNumber"] = v.Col
		}
	}
	key := strings.Join([]string{u.String(), v.Blocked, v.Directive, v.Policy, v.Sample, v.File, strconv.Itoa(v.Line), strconv.Itoa(v.Col), strconv.FormatBool(v.ReportOnly)}, "\n")
	if p.reports.said[key] {
		return
	}
	p.reports.said[key] = true
	l := &p.swHub().reports
	l.mu.Lock()
	defer l.mu.Unlock()
	l.age()
	r := Report{ID: newReportID(), URL: u.String(), Group: v.To, Type: "csp-violation", Time: time.Now(), Body: body, of: p.reports}
	if l.kept = append(l.kept, r); len(l.kept) > reportsAtMost {
		l.kept = slices.Delete(l.kept, 0, 1)
	}
	for _, w := range l.watch {
		w.report(r)
	}
}

func newReportID() string { return strings.ToUpper(strings.ReplaceAll(newClientID(), "-", "")) }

// reportedFile is the address of a script without what a report may not tell.
func reportedFile(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if s := u.Scheme; s != "http" && s != "https" {
		return s
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

// statusCode is that of the answer that p came with.
func (p *Page) statusCode() int {
	switch {
	case p.answer != nil && p.answer.StatusCode != 0:
		return p.answer.StatusCode
	case p.came != nil && p.came.status != 0:
		return p.came.status
	}
	return 200
}
