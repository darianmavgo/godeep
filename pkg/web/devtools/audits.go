package devtools

import (
	"cmp"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"godeep/pkg/pic"
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/js"
)

// Audits: the issues of the Issues panel (blink's inspector_audits_issue.cc).

func init() { Register("Audits", newAudits) }

type audits struct {
	s    *Session
	on   bool
	stop func() // of the page's issues

	looked   map[*content.Page]*lookedAt
	elements map[*content.Page]*seenElements
}

func newAudits(s *Session) Part {
	a := &audits{s: s}
	return Part{
		Commands: Commands{
			"enable":           func(*Call) (any, error) { a.enable(); return nil, nil },
			"disable":          func(*Call) (any, error) { a.on = false; a.leave(); return nil, nil },
			"checkFormsIssues": a.forms,

			"getEncodedResponse": a.encoded,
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
	for p := range a.looked {
		p.Watch(a, nil)
	}
	a.looked = nil
	a.leaveElements()
}

func (a *audits) enable() {
	if !a.on {
		a.on = true
		a.watch()
	}
}

type fields = map[string]any

func (a *audits) add(code, kind string, details fields) {
	issue := fields{"code": code, "details": fields{kind: details}}
	if asked, ok := details["request"].(fields); ok && code == "CorsIssue" { // it has a number, the same for every client
		sum := md5.Sum(fmt.Append(nil, asked["requestId"], asked["url"], details["corsErrorStatus"]))
		issue["issueId"] = fmt.Sprintf("%X", sum)
	}
	a.s.Event("Audits.issueAdded", fields{"issue": issue})
}

func (a *audits) watch() {
	p := a.s.page
	if p == nil {
		return
	}
	page := p.Request()
	ours := func(s *fetch.CookieStep) {
		// Those of the next page's own request wait for that page.
		if (s.Framed || s.ID != s.Document || s.ID == page && s.Open) && fetch.After(cmp.Or(s.Document, s.ID), page) {
			id := s.ID
			if !s.Open {
				id = "" // the Network panel doesn't have it
			}
			for _, n := range s.Notes() {
				a.cookie(n, s.Set, s.URL, s.Site, id)
			}
		}
	}
	steps, leave := a.s.target.Watch().Cookies(ours)
	before, stop := p.WatchIssues(a.tell)
	a.stop = func() { stop(); leave() }
	for _, s := range steps {
		ours(s)
	}
	for _, i := range before {
		a.tell(i)
	}
	a.watchForms(p)
	a.watchElements(p)
	if p.Doc != nil && p.URL != "" && p.URL != "about:blank" && p.Doc.LineQuirks() {
		a.quirks(p.Doc)
	}
}

// cookie tells of one that a page at address, or the request with the ID, has met.
func (a *audits) cookie(n cookies.Note, set bool, address, site, id string) {
	d := fields{"cookie": fields{"name": n.Name, "domain": n.Domain, "path": n.Path}, "operation": "ReadCookie", "cookieUrl": address,
		"cookieExclusionReasons": append([]string{}, n.Excluded...), "cookieWarningReasons": append([]string{}, n.Warned...)}
	if set {
		d["operation"] = "SetCookie"
	}
	if site != "" {
		d["siteForCookies"] = site
	}
	if id != "" {
		d["request"] = fields{"requestId": id, "url": address}
	}
	a.add("CookieIssue", "cookieIssueDetails", d)
}

func (a *audits) quirks(doc *dom.Node) {
	if p := a.s.Nodes().Page(doc); p != nil { // else the frame shows another by now
		a.add("QuirksModeIssue", "quirksModeIssueDetails", fields{"isLimitedQuirksMode": !doc.Quirks(), "documentNodeId": a.s.Nodes().Backend(doc),
			"url": p.URL, "frameId": a.s.Nodes().FrameIDOf(doc), "loaderId": fmt.Sprintf("%p", p)})
	}
}

// violationType is what a policy was broken with (ContentSecurityPolicyViolationType).
var violationType = map[string]string{"inline": "kInlineViolation", "eval": "kEvalViolation", "wasm-eval": "kWasmEvalViolation",
	"trusted-types-sink": "kTrustedTypesSinkViolation", "trusted-types-policy": "kTrustedTypesPolicyViolation"}

// mixedType is MixedContentResourceType for a destination.
var mixedType = map[string]string{"audio": "Audio", "video": "Video", "image": "Image", "font": "Font", "iframe": "Frame", "manifest": "Manifest",
	"script": "Script", "style": "Stylesheet", "track": "Track", "worker": "Worker", "sharedworker": "SharedWorker", "serviceworker": "ServiceWorker",
	"eventsource": "EventSource", "object": "PluginResource", "embed": "PluginResource", "prefetch": "Prefetch", "empty": "Resource", "fetch": "Resource", "xhr": "XMLHttpRequest", "websocket": "Resource"}

// in calls fn with the name of the frame that shows p, on the page's goroutine if it
// isn't the page itself.
func (a *audits) in(p *content.Page, fn func(frame string)) {
	page := a.s.page
	if page == nil || p == page || p == nil {
		fn(a.s.FrameID())
	} else if rt := page.Runtime; rt != nil {
		rt.Post(func() {
			if a.s.page == page && p.Doc != nil {
				fn(a.s.Nodes().FrameIDOf(p.Doc))
			}
		})
	}
}

// tell sends i. It runs on any goroutine.
func (a *audits) tell(i content.Issue) {
	switch {
	case i.Cookie != nil:
		a.cookie(i.Cookie.Note, i.Cookie.Set, i.URL, i.Cookie.Site, "")
	case i.Waits:
		a.add("PerformanceIssue", "performanceIssueDetails", fields{"performanceIssueType": "DocumentCookie",
			"sourceCodeLocation": fields{"url": i.URL, "lineNumber": i.Line - 1, "columnNumber": max(i.Col-1, 0)}})
	case i.Quirks != nil:
		a.quirks(i.Quirks)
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
		if i.Node != nil {
			d["violatingNodeId"] = a.s.Nodes().Backend(i.Node)
		}
		a.add("ContentSecurityPolicyIssue", "contentSecurityPolicyIssueDetails", d)
	case i.Deprecated != "":
		a.in(i.In, func(frame string) {
			a.add("DeprecationIssue", "deprecationIssueDetails", fields{"affectedFrame": fields{"frameId": frame}, "type": i.Deprecated,
				"sourceCodeLocation": fields{"url": i.URL, "lineNumber": i.Line - 1, "columnNumber": i.Col - 1}})
		})
	case i.Blocked != "":
		a.in(i.In, func(frame string) {
			asked := fields{"url": i.URL}
			if i.Request != "" {
				asked["requestId"] = i.Request
			}
			d := fields{"request": asked, "parentFrame": fields{"frameId": frame}, "reason": i.Blocked}
			if strings.HasPrefix(i.Blocked, "NotSame") {
				d["reason"] = "Corp" + i.Blocked
			}
			if i.Node != nil {
				d["blockedFrame"] = fields{"frameId": a.s.Nodes().FrameIn(i.Node)}
			}
			a.add("BlockedByResponseIssue", "blockedByResponseIssueDetails", d)
		})
	case i.Sheet != nil:
		failed := fields{"url": i.URL, "failureMessage": "net::ERR_ABORTED"}
		if status, blocked := (*fetch.StatusError)(nil), (*fetch.BlockedError)(nil); errors.As(i.Sheet, &blocked) {
			failed["failureMessage"] = blocked.Error()
		} else if !errors.As(i.Sheet, &status) {
			failed["failureMessage"] = errorText(i.Sheet)
		}
		if i.Request != "" {
			failed["requestId"] = i.Request
		}
		file, line, col := i.By.Place()
		a.add("StylesheetLoadingIssue", "stylesheetLoadingIssueDetails", fields{"styleSheetLoadingIssueReason": "RequestFailed", "failedRequestInfo": failed,
			"sourceCodeLocation": fields{"url": file, "lineNumber": line - 1, "columnNumber": col}})
	case i.Rule != nil:
		at := fields{"url": i.URL, "lineNumber": i.Line - 1, "columnNumber": i.Col}
		if i.Rule.Import {
			a.add("StylesheetLoadingIssue", "stylesheetLoadingIssueDetails", fields{"styleSheetLoadingIssueReason": "LateImportRule", "sourceCodeLocation": at})
			return
		}
		d := fields{"sourceCodeLocation": at, "propertyRuleIssueReason": map[string]string{"name": "InvalidName", "syntax": "InvalidSyntax",
			"inherits": "InvalidInherits", "initial-value": "InvalidInitialValue"}[i.Rule.Of]}
		if i.Rule.Given {
			d["propertyValue"] = i.Rule.Value
		}
		a.add("PropertyRuleIssue", "propertyRuleIssueDetails", d)
	case i.CORS != nil:
		code, parameter, at := "InvalidResponse", "", i.URL
		if e := (*fetch.CORSError)(nil); errors.As(i.CORS, &e) {
			if code, parameter = e.Status(); e.At != nil {
				at = e.At.String()
			}
		} else if errors.Is(i.CORS, fetch.ErrCORS) { // the local network
			code = "LocalNetworkAccessPermissionDenied"
		}
		space, policy := map[string]string{"loopback": "Loopback", "local": "Local"}[i.Space], "PermissionBlock"
		if space == "" {
			space = "Public"
		}
		if !i.Secure {
			policy = "BlockFromInsecureToMorePrivate"
		}
		asked := fields{"url": at}
		if id := fetch.RequestOf(i.CORS); id != "" {
			asked["requestId"] = id
		}
		by := i.Origin    // as the address of its root
		if by == "null" { // of a sandbox, say
			by = ""
		} else if by != "" {
			by += "/"
		}
		a.add("CorsIssue", "corsIssueDetails", fields{"corsErrorStatus": fields{"corsError": code, "failedParameter": parameter},
			"isWarning": false, "request": asked, "initiatorOrigin": by,
			"clientSecurityState": fields{"initiatorIPAddressSpace": space, "initiatorIsSecureContext": i.Secure, "localNetworkAccessRequestPolicy": policy}})
	case i.Forms:
		a.s.target.Do(func(*content.Page) {
			if a.on && a.looked[i.In] == nil {
				a.formsOf(i.In)
				a.watchElements(i.In)
			}
		})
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

// encoded says how large a picture that has come would be as a file of another type.
func (a *audits) encoded(c *Call) (any, error) {
	var in struct {
		RequestID *string  `json:"requestId"`
		Encoding  *string  `json:"encoding"`
		Quality   *float64 `json:"quality"`
		SizeOnly  bool     `json:"sizeOnly"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.RequestID == nil || in.Encoding == nil {
		return nil, invalid("Invalid parameters")
	}
	if !slices.Contains([]string{"webp", "jpeg", "png"}, *in.Encoding) {
		return nil, invalid("Invalid encoding")
	}
	got, err := a.s.bodyOf(c)
	if err != nil {
		return nil, err
	}
	var file []byte
	if m, _ := got.(map[string]any); m["base64Encoded"] == true {
		file, _ = base64.StdEncoding.DecodeString(m["body"].(string))
	}
	if len(file) == 0 {
		return nil, errors.New("Failed to decode original image")
	}
	quality := 1.0
	if in.Quality != nil {
		quality = *in.Quality
	}
	var out []byte
	if img, _, err := pic.Decode(file); err != nil {
		return nil, errors.New("Could not encode image with given settings")
	} else if out, err = js.EncodePicture(img, "image/"+*in.Encoding, quality); err != nil {
		return nil, errors.New("Could not encode image with given settings")
	}
	r := fields{"originalSize": len(file), "encodedSize": len(out)}
	if !in.SizeOnly {
		r["body"] = base64.StdEncoding.EncodeToString(out)
	}
	return r, nil
}

func (a *audits) forms(c *Call) (any, error) {
	var look func(p *content.Page)
	look = func(p *content.Page) {
		if at := a.looked[p]; at != nil && p.Doc != nil {
			a.tellForms(p, at)
		}
		p.Frames(func(_ *dom.Node, sub *content.Page) { look(sub) })
	}
	if a.on && c.Page != nil {
		look(c.Page)
	}
	return fields{"formIssues": []any{}}, nil // all of them come as events
}
