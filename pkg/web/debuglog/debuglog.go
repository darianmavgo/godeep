// Package debuglog is the browser's debug log: what it does for a page, in
// order and with the reasons, in words that Chromium's own logs can be brought
// to as well (tools/modecheck -logs), so that the two can be compared.
//
// It is off unless a program asks for it: a nil *Log is one that is off, and a
// place that logs looks at that before it makes anything.
//
// What is private stays out of it: no value of a cookie, a storage or a header
// that could be a secret, no bodies, and of addresses not the values of their
// parameters. Pages of this computer are the exception, as they are made up, and
// so is a log that is told to have secrets: it adds them as facts of their own.
package debuglog

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NoName stands for the name of a cookie that has only a value.
const NoName = "(no name)"

// What an event is about.
const (
	Version    = "version"    // the first one: Where is the browser and its version
	Request    = "request"    // is sent to a server; Where: METHOD address
	Response   = "response"   // its answer
	Cache      = "cache"      // an answer came without a server; Where: address
	Connection = "connection" // is opened; Where: host:port
	Cookie     = "cookie"     // is offered by a server or a script; Where: name; address
	CookieSend = "cookie-out" // goes with a request or is held back; Where: name; address
	Script     = "script"     // runs; Where: address
	Console    = "console"    // Where: the message
	Storage    = "storage"    // is changed; Where: which, what, key
	Load       = "load"       // Where: a step; address of the document
	Style      = "style"      // the styles are worked out again; Where: address of the document
	Layout     = "layout"     // likewise
	Thrown     = "thrown"     // an error that nothing has caught; Where: address of the document
	Message    = "message"    // from one window to another; Where: how; address of the document
	Worker     = "worker"     // Where: a step; its address
)

// Event is one line of a log.
type Event struct {
	MS    float64           `json:"ms"` // since the log began
	What  string            `json:"what"`
	Where string            `json:"where,omitempty"`
	Facts map[string]string `json:"facts,omitempty"`
}

// Log takes events from any goroutine.
type Log struct {
	mu    sync.Mutex
	begun time.Time
	out   *json.Encoder
	err   error
	whole bool
}

// New is a log that writes a line of JSON to w for each event. The browser is
// its name and version.
func New(w io.Writer, browser string) *Log {
	l := &Log{begun: time.Now(), out: json.NewEncoder(w)}
	l.out.SetEscapeHTML(false)
	l.Add(Version, browser)
	return l
}

// WithSecrets has l write down values of cookies, storage and headers and whole
// addresses as well. Call it before anything is logged.
func (l *Log) WithSecrets() *Log {
	l.whole = true
	return l
}

// Secret is a fact for Add, named "whole NAME", if l has secrets, or nothing.
func (l *Log) Secret(name, value string) []string {
	if l == nil || !l.whole {
		return nil
	}
	return []string{"whole " + name, value}
}

// On reports whether anything is logged.
func (l *Log) On() bool { return l != nil }

// Add logs an event; facts are names and values in turn, and an empty value is
// left out. Where a fact takes work to make, ask On first.
func (l *Log) Add(what, where string, facts ...string) {
	if l == nil {
		return
	}
	e := Event{What: what, Where: where}
	for i := 0; i+1 < len(facts); i += 2 {
		if facts[i+1] != "" {
			if e.Facts == nil {
				e.Facts = map[string]string{}
			}
			e.Facts[facts[i]] = facts[i+1]
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e.MS = float64(time.Since(l.begun).Microseconds()) / 1000
	if err := l.out.Encode(e); err != nil && l.err == nil {
		l.err = err
	}
}

// Err is the first error of writing.
func (l *Log) Err() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Read reads a log.
func Read(r io.Reader) ([]Event, error) {
	var out []Event
	d := json.NewDecoder(r)
	for {
		var e Event
		switch err := d.Decode(&e); err {
		case nil:
			out = append(out, e)
		case io.EOF:
			return out, nil
		default:
			return out, err
		}
	}
}

// Local reports whether u is of this computer.
func Local(u *url.URL) bool {
	if u == nil {
		return false
	}
	if u.Scheme == "about" || u.Scheme == "file" {
		return true
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Address is an address without what may be private in it: the names of its
// parameters stay, and of their values the length.
func Address(u *url.URL) string {
	if u == nil {
		return ""
	}
	if u.Scheme == "data" || u.Scheme == "blob" {
		return u.Scheme + ":"
	}
	if u.Scheme == "about" {
		return u.String()
	}
	c := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	if c.Path == "" {
		c.Path = "/"
	}
	if Local(u) {
		return c.String()
	}
	c.RawQuery = ""
	parts := strings.Split(c.EscapedPath(), "/")
	for i, p := range parts {
		if len(p) > 0 && (aMail.MatchString(p) || aSecret.MatchString(p) || aNumber.MatchString(p)) {
			parts[i] = cut(p)
		}
	}
	s := c.Scheme + "://" + c.Host + strings.Join(parts, "/")
	sep := "?"
	for _, kv := range strings.Split(u.RawQuery, "&") {
		k, v, has := strings.Cut(kv, "=")
		if k == "" {
			continue
		}
		if !plainName.MatchString(k) {
			k = cut(k)
		}
		s, sep = s+sep+k, "&"
		if has {
			s += "=" + cut(v)
		}
	}
	return s
}

// AddressOf is Address of what is written as raw.
func AddressOf(raw string) string {
	if strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "blob:") {
		return raw[:5]
	}
	u, err := url.Parse(raw)
	if err != nil {
		return cut(raw)
	}
	return Address(u)
}

func cut(s string) string { return "(" + strconv.Itoa(len(s)) + ")" }

var (
	plainName = regexp.MustCompile(`^[A-Za-z_.\-\[\]%]{1,32}[0-9]{0,3}$`)
	anAddress = regexp.MustCompile(`(?i)\b(?:https?|wss?|blob|data):[^\s"'<>)]+`)
	aMail     = regexp.MustCompile(`[^\s"'<>:=(]+(?:@|%40)[^\s"'<>),]+`)
	aSecret   = regexp.MustCompile(`[A-Za-z0-9_\-+/=%]*[0-9][A-Za-z0-9_\-+/=%]{15,}|[A-Za-z0-9_\-+/=%]{40,}`)
	aNumber   = regexp.MustCompile(`[0-9][0-9 \-]{4,}[0-9]`)
)

// Text is a message of a page at address, on one line and cut to a length. Of
// a page that isn't of this computer, what looks like a secret, a number or a
// mail address is left out.
func Text(address, s string) string {
	page, err := url.Parse(address)
	if err != nil || !Local(page) {
		var b strings.Builder
		words := func(s string) {
			for _, re := range []*regexp.Regexp{aMail, aSecret, aNumber} {
				s = re.ReplaceAllStringFunc(s, cut)
			}
			b.WriteString(s)
		}
		at := 0
		for _, m := range anAddress.FindAllStringIndex(s, -1) {
			words(s[at:m[0]])
			b.WriteString(AddressOf(s[m[0]:m[1]]))
			at = m[1]
		}
		words(s[at:])
		s = b.String()
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 1000 {
		s = string(r[:1000]) + "…"
	}
	return s
}

// headers whose values say nothing of a person.
var public = []string{
	"accept", "accept-encoding", "accept-language", "access-control-request-headers", "access-control-request-method",
	"cache-control", "connection", "content-type", "dnt", "pragma", "priority", "purpose", "range", "sec-purpose", "te",
	"upgrade-insecure-requests", "user-agent", "x-requested-with", "save-data", "device-memory", "dpr", "viewport-width",
}

// Header is a header's value as a log has it.
func Header(to *url.URL, name, value string) string {
	name = strings.ToLower(name)
	switch {
	case name == "cookie":
		var names []string
		for _, c := range strings.Split(value, ";") {
			n, _, _ := strings.Cut(strings.TrimSpace(c), "=")
			names = append(names, n)
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	case name == "authorization" || name == "proxy-authorization":
		return cut(value)
	case name == "referer" || name == "origin":
		if value == "null" {
			return value
		}
		return AddressOf(value)
	case Local(to), strings.HasPrefix(name, "sec-"), slices.Contains(public, name):
		return value
	}
	return cut(value)
}

// Sent is the facts of a request with the headers h.
func Sent(to *url.URL, h http.Header) []string {
	var out []string
	for k, v := range h {
		k = strings.ToLower(k)
		if k != "host" && k != "connection" && k != "content-length" { // what HTTP/1 alone has
			out = append(out, k, Header(to, k, strings.Join(v, ", ")))
		}
	}
	return out
}
