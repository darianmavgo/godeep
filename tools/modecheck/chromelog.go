package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/debuglog"
)

// What Chrome writes of itself, in the words of Gomium's debug log: its network
// log (--log-net-log), its trace (--trace-startup) and its own log
// (--enable-logging). All have the same clock or say how theirs differs.

type netLog struct {
	Constants struct {
		ClientInfo     struct{ Name, Version string }
		LogEventTypes  map[string]int
		LogSourceType  map[string]int
		TimeTickOffset json.Number
	}
	Events []struct {
		Type, Phase int
		Time        string // milliseconds
		Source      struct{ ID, Type int }
		Params      struct {
			URL       string
			Method    string
			Headers   []string
			Status    string
			Operation string
			Name      string
			Domain    string
			GroupID   string `json:"group_id"`
			NetError  int    `json:"net_error"`
			Isolation string `json:"network_isolation_key"`
			Kind      string `json:"request_type"`
			Initiator string
		}
	}
}

// decode reads JSON, and leaves out what isn't of the type it is asked as: other
// events have the same names for other things.
func decode(r io.Reader, to any) error {
	err := json.NewDecoder(r).Decode(to)
	var other *json.UnmarshalTypeError
	if errors.As(err, &other) {
		return nil
	}
	return err
}

const (
	begins     = 1    // Phase
	notInCache = -400 // of a request that is for the cache alone
)

// ofChrome are requests that Chrome makes for itself in the name of Google's site.
var ofChrome = regexp.MustCompile(`^https://(accounts\.google\.com/ListAccounts|www\.google\.com/async/)`)

// ticks is an event with the time of Chrome's clock, in milliseconds.
type ticks struct {
	at float64
	debuglog.Event
}

func event(at float64, what, where string, facts ...string) ticks {
	e := ticks{at, debuglog.Event{What: what, Where: where}}
	for i := 0; i+1 < len(facts); i += 2 {
		if facts[i+1] != "" {
			if e.Facts == nil {
				e.Facts = map[string]string{}
			}
			e.Facts[facts[i]] = facts[i+1]
		}
	}
	return e
}

// asked is one request of the network log, with its redirects.
type asked struct {
	ours        bool // of a page, not of Chrome itself
	method, url string
	sent        bool // this hop
	answered    bool
	proto       string
	failed      int
}

// readNet reads the network log. It returns the browser with its version, and
// what its ticks are ahead of Unix time, in milliseconds. With whole it has the
// values of headers and cookies and whole addresses, as debuglog.Log.WithSecrets.
func readNet(r io.Reader, whole bool) (events []ticks, browser string, offset float64, err error) {
	var n netLog
	if err := decode(r, &n); err != nil {
		return nil, "", 0, fmt.Errorf("the network log: %w", err)
	}
	names := map[int]string{}
	for k, v := range n.Constants.LogEventTypes {
		names[v] = k
	}
	offset, _ = n.Constants.TimeTickOffset.Float64()
	reqs := map[int]*asked{}
	hosts := map[string]bool{}     // that pages have asked
	fromServer := map[string]int{} // cookies that answers brought
	add := func(e ticks) { events = append(events, e) }
	where := func(q *asked) string { return q.method + " " + debuglog.AddressOf(q.url) }
	hop := func(at float64, q *asked) {
		if q != nil && q.ours && !q.sent && q.url != "" && q.failed == 0 {
			add(event(at, debuglog.Cache, debuglog.AddressOf(q.url), "kept", "in its cache"))
		}
	}
	type dial struct {
		at   float64
		host string
	}
	var dials []dial
	type jar struct {
		at           float64
		name, domain string
	}
	var added []jar
	for _, e := range n.Events {
		at, _ := strconv.ParseFloat(e.Time, 64)
		p := &e.Params
		q := reqs[e.Source.ID]
		switch name := names[e.Type]; name {
		case "URL_REQUEST_START_JOB":
			if e.Phase != begins {
				break
			}
			if q == nil {
				q = &asked{}
				reqs[e.Source.ID] = q
			} else {
				hop(at, q)
			}
			// Chrome's own requests are of no page.
			q.ours = strings.HasPrefix(p.URL, "http") && (p.Kind == "main frame" || p.Kind == "subframe" || strings.Contains(p.Isolation, "http")) && !ofChrome.MatchString(p.URL)
			q.method, q.url, q.sent, q.answered, q.failed = p.Method, p.URL, false, false, 0
			if u, err := url.Parse(p.URL); err == nil && q.ours {
				hosts[u.Host] = true
			}
		case "HTTP_TRANSACTION_SEND_REQUEST_HEADERS", "HTTP_TRANSACTION_HTTP2_SEND_REQUEST_HEADERS", "HTTP_TRANSACTION_QUIC_SEND_REQUEST_HEADERS":
			if q == nil || !q.ours {
				break
			}
			q.sent = true
			q.proto = map[string]string{"HTTP_TRANSACTION_SEND_REQUEST_HEADERS": "http/1.1", "HTTP_TRANSACTION_HTTP2_SEND_REQUEST_HEADERS": "h2"}[name]
			q.proto = cmp.Or(q.proto, "h3")
			h := http.Header{}
			for _, l := range p.Headers {
				if k, v, ok := strings.Cut(l, ": "); ok && !strings.HasPrefix(l, ":") {
					h.Add(k, v)
				}
			}
			u, _ := url.Parse(q.url)
			facts := []string{"for", h.Get("Sec-Fetch-Dest")}
			for i, s := range debuglog.Sent(u, h) {
				if i%2 == 0 {
					s = "header " + s
				}
				facts = append(facts, s)
			}
			if whole {
				facts = append(facts, "whole address", q.url)
				facts = append(facts, wholeHeaders("header ", p.Headers)...)
			}
			add(event(at, debuglog.Request, where(q), facts...))
		case "HTTP_TRANSACTION_READ_RESPONSE_HEADERS":
			if q == nil || !q.ours || len(p.Headers) == 0 {
				break
			}
			q.answered = true
			status, to := "", ""
			if f := strings.Fields(p.Headers[0]); len(f) > 1 {
				status = f[1]
			}
			for _, l := range p.Headers[1:] {
				if k, v, _ := strings.Cut(l, ": "); strings.EqualFold(k, "location") {
					if base, err := url.Parse(q.url); err == nil {
						if u, err := base.Parse(v); err == nil {
							to = debuglog.Address(u)
						}
					}
				}
			}
			facts := []string{"status", status, "protocol", q.proto, "to", to}
			if whole {
				facts = append(facts, "whole address", q.url)
				facts = append(facts, wholeHeaders("answered ", p.Headers[1:])...)
			}
			add(event(at, debuglog.Response, where(q), facts...))
		case "FAILED", "CANCELLED":
			if q != nil {
				q.failed = cmp.Or(p.NetError, -1)
			}
		case "REQUEST_ALIVE":
			if e.Phase == begins || q == nil {
				break
			}
			if p.NetError != 0 {
				q.failed = p.NetError
			}
			hop(at, q)
			if q.ours && q.failed != 0 && q.failed != notInCache && !q.answered { // else the page didn't take the answer
				add(event(at, debuglog.Response, where(q), "error", "net error "+strconv.Itoa(q.failed)))
			}
			delete(reqs, e.Source.ID)
		case "COOKIE_INCLUSION_STATUS":
			if q == nil || !q.ours || p.Operation != "store" && p.Operation != "send" {
				break
			}
			why := ""
			var all []string
			for _, s := range strings.Split(p.Status, ", ") {
				if s, ok := strings.CutPrefix(s, "EXCLUDE_"); ok {
					all = append(all, s)
				}
			}
			why = strings.Join(all, " ")
			u, _ := url.Parse(q.url)
			name := cmp.Or(p.Name, unnamed)
			if p.Operation == "store" {
				if why == "" {
					fromServer[p.Name+";"+p.Domain]++
				}
				add(event(at, debuglog.Cookie, name+"; "+u.Hostname(), "by", "server", "result", pick(why == "", "kept", "refused"), "why", why))
			} else if why == "" {
				add(event(at, debuglog.CookieSend, name+"; "+where(q), "result", "sent"))
			} else if !slices.Contains(all, "NOT_ON_PATH") && !slices.Contains(all, "DOMAIN_MISMATCH") { // or it isn't about this site
				add(event(at, debuglog.CookieSend, name+"; "+where(q), "result", "held back", "why", why))
			}
		case "COOKIE_STORE_COOKIE_ADDED":
			if p.Name != "" {
				added = append(added, jar{at, p.Name, p.Domain})
			}
		case "SOCKET_POOL_CONNECT_JOB_CREATED":
			g, _, _ := strings.Cut(p.GroupID, " ")
			g = g[strings.LastIndex(g, "/")+1:]
			if g != "" {
				dials = append(dials, dial{at, g})
			}
		}
	}
	for _, d := range dials {
		if hosts[d.host] || hosts[strings.TrimSuffix(strings.TrimSuffix(d.host, ":443"), ":80")] {
			add(event(d.at, debuglog.Connection, d.host))
		}
	}
	for _, c := range added {
		if k := c.name + ";" + c.domain; fromServer[k] > 0 {
			fromServer[k]--
			continue
		}
		add(event(c.at, debuglog.Cookie, c.name+"; "+strings.TrimPrefix(c.domain, "."), "by", "script", "result", "kept"))
	}
	return events, n.Constants.ClientInfo.Name + " " + n.Constants.ClientInfo.Version, offset, nil
}

// wholeHeaders are facts with the values of lines, NAME: VALUE, one for each name.
func wholeHeaders(kind string, lines []string) []string {
	h := http.Header{}
	for _, l := range lines {
		if k, v, ok := strings.Cut(l, ": "); ok && !strings.HasPrefix(l, ":") {
			h.Add(k, v)
		}
	}
	var out []string
	for k, v := range h {
		out = append(out, "whole "+kind+strings.ToLower(k), strings.Join(v, ", "))
	}
	return out
}

// unnamed is a cookie whose name Chrome didn't write down: it leaves that out
// unless it is told to write secrets too.
const unnamed = "(not named)"

func pick(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

type traceEvent struct {
	Name, Ph string
	Ts       float64 // microseconds
	Args     struct {
		Frame     string
		FileName  string
		Data      struct{ Frame, URL string }
		BeginData struct{ Frame string }
		Elements  int `json:"elementCount"`
	}
}

// readTrace reads the trace: loading, scripts, styles and layout.
func readTrace(r io.Reader) ([]ticks, error) {
	var t struct {
		TraceEvents []traceEvent
	}
	if err := decode(r, &t); err != nil {
		return nil, fmt.Errorf("the trace: %w", err)
	}
	slices.SortStableFunc(t.TraceEvents, func(a, b traceEvent) int { return cmp.Compare(a.Ts, b.Ts) })
	var out []ticks
	frames := map[string]string{} // what each frame shows
	told := map[string]bool{}     // the steps of that: the empty document before the next one has some too
	steps := map[string]string{"domInteractive": "parsed", "domContentLoadedEventStart": "DOMContentLoaded", "loadEventStart": "load"}
	for _, e := range t.TraceEvents {
		if e.Ph == "E" || e.Ph == "f" || e.Ph == "s" {
			continue
		}
		at := e.Ts / 1000
		frame := cmp.Or(e.Args.Frame, e.Args.Data.Frame, e.Args.BeginData.Frame)
		doc := frames[frame]
		switch e.Name {
		case "CommitLoad":
			u := e.Args.Data.URL
			if !strings.HasPrefix(u, "http") && !strings.HasPrefix(u, "file:") && !strings.HasPrefix(u, "data:") && !strings.HasPrefix(u, "blob:") && u != "about:srcdoc" {
				u = ""
			}
			frames[e.Args.Data.Frame] = u
			for step := range steps {
				delete(told, step+e.Args.Data.Frame)
			}
			if u != "" {
				out = append(out, event(at, debuglog.Load, "document; "+debuglog.AddressOf(u)))
			}
		case "domInteractive", "domContentLoadedEventStart", "loadEventStart":
			if doc != "" && !told[e.Name+frame] {
				told[e.Name+frame] = true
				out = append(out, event(at, debuglog.Load, steps[e.Name]+"; "+debuglog.AddressOf(doc)))
			}
		case "EvaluateScript", "v8.evaluateModule":
			if u := cmp.Or(e.Args.Data.URL, e.Args.FileName); doc != "" && u != "" {
				if u == doc {
					out = append(out, event(at, debuglog.Script, "in "+debuglog.AddressOf(doc)))
				} else {
					out = append(out, event(at, debuglog.Script, debuglog.AddressOf(u)))
				}
			}
		case "UpdateLayoutTree":
			if doc != "" && e.Args.Elements > 0 {
				out = append(out, event(at, debuglog.Style, debuglog.AddressOf(doc), "elements", strconv.Itoa(e.Args.Elements)))
			}
		case "Layout":
			if doc != "" {
				out = append(out, event(at, debuglog.Layout, debuglog.AddressOf(doc)))
			}
		}
	}
	return out, nil
}

var (
	logLine     = regexp.MustCompile(`^\[\d+:\d+:(\d{4}/\d{6}\.\d+):`)
	consoleLine = regexp.MustCompile(`^\[\d+:\d+:(\d{4}/\d{6}\.\d+):[A-Z0-9]+:CONSOLE[:(]\d+\)?\] "(?s:(.*))", source: (.*) \(\d+\)$`)
)

// readConsole reads the consoles of the pages from Chrome's own log, whose times
// are of this year and this place; offset is as readNet's.
func readConsole(r io.Reader, offset float64, now time.Time) ([]ticks, error) {
	var out []ticks
	var entry string
	done := func() {
		m := consoleLine.FindStringSubmatch(entry)
		if m == nil || strings.HasPrefix(m[3], "chrome") || strings.HasPrefix(m[3], "devtools:") {
			return
		}
		t, err := time.ParseInLocation("2006 0102/150405.000", strconv.Itoa(now.Year())+" "+m[1], now.Location())
		if err != nil {
			return
		}
		out = append(out, event(float64(t.UnixMicro())/1000-offset, debuglog.Console, debuglog.Text(m[3], m[2])))
	}
	s := bufio.NewScanner(r)
	s.Buffer(nil, 16<<20)
	for s.Scan() {
		line := strings.TrimSuffix(s.Text(), "\r")
		if logLine.MatchString(line) {
			done()
			entry = line
		} else {
			entry += "\n" + line // of a message with more lines
		}
	}
	done()
	return out, s.Err()
}

// inOrder is the log of all of them, from the first request on.
func inOrder(browser string, parts ...[]ticks) []debuglog.Event {
	all := slices.Concat(parts...)
	slices.SortStableFunc(all, func(a, b ticks) int { return cmp.Compare(a.at, b.at) })
	out := []debuglog.Event{{What: debuglog.Version, Where: browser}}
	for _, e := range all {
		e.MS = float64(int64((e.at-all[0].at)*1000)) / 1000
		out = append(out, e.Event)
	}
	return out
}
