package devtools

import (
	"errors"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

// Audits: the issues of the Issues panel (blink's inspector_audits_issue.cc). Not
// there yet: cookies, answers blocked by COEP and CORP, deprecations, style sheets
// that don't load, and getEncodedResponse.

func init() { Register("Audits", newAudits) }

type audits struct {
	s    *Session
	on   bool
	stop func() // of the page's issues
}

func newAudits(s *Session) Part {
	a := &audits{s: s}
	return Part{
		Commands: Commands{
			"enable":           func(*Call) (any, error) { a.enable(); return nil, nil },
			"disable":          func(*Call) (any, error) { a.on = false; a.leave(); return nil, nil },
			"checkFormsIssues": a.forms,
		},
		Page: func(*content.Page) {
			if a.on {
				a.leave()
				a.watch()
			}
		},
		Close: a.leave,
	}
}

func (a *audits) leave() {
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
}

func (a *audits) enable() {
	if !a.on {
		a.on = true
		a.watch()
	}
}

type fields = map[string]any

func (a *audits) add(code, kind string, details fields) {
	a.s.Event("Audits.issueAdded", fields{"issue": fields{"code": code, "details": fields{kind: details}}})
}

func (a *audits) watch() {
	p := a.s.page
	if p == nil {
		return
	}
	before, stop := p.WatchIssues(a.tell)
	a.stop = stop
	for _, i := range before {
		a.tell(i)
	}
	if p.Doc != nil && p.URL != "" && p.URL != "about:blank" && p.Doc.LineQuirks() {
		a.add("QuirksModeIssue", "quirksModeIssueDetails", fields{"isLimitedQuirksMode": !p.Doc.Quirks(), "documentNodeId": a.s.nodeID(p.Doc),
			"url": p.URL, "frameId": a.s.FrameID(), "loaderId": a.s.LoaderID()})
	}
}

// nodeID is n as the protocol's BackendNodeId.
func (s *Session) nodeID(n *dom.Node) int {
	if p := s.page; p.EnsureJS() == nil && p.JSDOM != nil {
		return p.JSDOM.ID(n)
	}
	return 0
}

func (s *Session) nodeOf(id int) *dom.Node {
	if p := s.page; p.EnsureJS() == nil && p.JSDOM != nil {
		return p.JSDOM.Node(id)
	}
	return nil
}

// violationType is what a policy was broken with (ContentSecurityPolicyViolationType).
var violationType = map[string]string{"inline": "kInlineViolation", "eval": "kEvalViolation", "wasm-eval": "kWasmEvalViolation",
	"trusted-types-sink": "kTrustedTypesSinkViolation", "trusted-types-policy": "kTrustedTypesPolicyViolation"}

// mixedType is MixedContentResourceType for a destination.
var mixedType = map[string]string{"audio": "Audio", "video": "Video", "image": "Image", "font": "Font", "iframe": "Frame", "manifest": "Manifest",
	"script": "Script", "style": "Stylesheet", "track": "Track", "worker": "Worker", "sharedworker": "SharedWorker", "serviceworker": "ServiceWorker",
	"eventsource": "EventSource", "object": "PluginResource", "embed": "PluginResource", "prefetch": "Prefetch", "empty": "Resource", "fetch": "Resource"}

// tell sends i. It runs on any goroutine.
func (a *audits) tell(i content.Issue) {
	switch {
	case i.Violation != nil:
		v := i.Violation
		kind := violationType[v.Blocked]
		d := fields{"violatedDirective": v.Directive, "isReportOnly": v.ReportOnly}
		if kind == "" {
			kind, d["blockedURL"] = "kURLViolation", v.Blocked
		}
		d["contentSecurityPolicyViolationType"] = kind
		if v.Line > 0 {
			d["sourceCodeLocation"] = fields{"url": v.File, "lineNumber": v.Line - 1, "columnNumber": max(v.Col-1, 0)}
		}
		a.add("ContentSecurityPolicyIssue", "contentSecurityPolicyIssueDetails", d)
	case i.CORS != nil:
		code, parameter, at := "InvalidResponse", "", i.URL
		if e := (*fetch.CORSError)(nil); errors.As(i.CORS, &e) {
			if code, parameter = e.Status(); e.At != nil {
				at = e.At.String()
			}
		} else if errors.Is(i.CORS, fetch.ErrCORS) { // the local network
			code = "LocalNetworkAccessPermissionDenied"
		}
		a.add("CorsIssue", "corsIssueDetails", fields{"corsErrorStatus": fields{"corsError": code, "failedParameter": parameter},
			"isWarning": false, "request": fields{"url": at}, "initiatorOrigin": i.Origin})
	case i.Mixed != "":
		d := fields{"resolutionStatus": "MixedContentBlocked", "insecureURL": i.URL, "mainResourceURL": i.Page, "request": fields{"url": i.URL}}
		if i.Upgraded {
			d["resolutionStatus"] = "MixedContentAutomaticallyUpgraded"
		}
		if kind := mixedType[i.Mixed]; kind != "" {
			d["resourceType"] = kind
		}
		a.add("MixedContentIssue", "mixedContentIssueDetails", d)
	}
}

func (a *audits) forms(c *Call) (any, error) {
	if c.Page != nil && c.Page.Doc != nil && a.on {
		for _, i := range formIssues(c.Page.Doc) {
			d := fields{"errorType": i.kind, "frameId": a.s.FrameID(), "violatingNodeId": a.s.nodeID(i.node)}
			if i.attr != "" {
				d["violatingNodeAttribute"] = i.attr
			}
			a.add("GenericIssue", "genericIssueDetails", d)
		}
	}
	return fields{"formIssues": []any{}}, nil // all of them come as events
}
