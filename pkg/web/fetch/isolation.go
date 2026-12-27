package fetch

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"

	"godeep/pkg/web/cookies"
)

// Values of Cross-Origin-Embedder-Policy. "" is unsafe-none.
const (
	RequireCORP    = "require-corp"
	Credentialless = "credentialless"
)

// EmbedderPolicy is the Cross-Origin-Embedder-Policy of an answer. What isn't one
// counts for nothing (cross_origin_embedder_policy_parser.cc).
func EmbedderPolicy(h http.Header) string {
	switch t := headerToken(h, "Cross-Origin-Embedder-Policy"); t {
	case RequireCORP, Credentialless:
		return t
	}
	return ""
}

// OpenerPolicy is its Cross-Origin-Opener-Policy, "" for unsafe-none.
func OpenerPolicy(h http.Header) string {
	switch t := headerToken(h, "Cross-Origin-Opener-Policy"); t {
	case "same-origin", "same-origin-allow-popups", "noopener-allow-popups":
		return t
	}
	return ""
}

// headerToken is the token of a header that is a structured item (RFC 9651), "" if
// it's something else. Two of the header are none, as they make a list.
func headerToken(h http.Header, name string) string {
	s := strings.Trim(strings.Join(h.Values(name), ", "), " ")
	n := 0
	for n < len(s) && tokenByte(s[n], n == 0) {
		n++
	}
	if n == 0 || !itemParams(s[n:]) {
		return ""
	}
	return s[:n]
}

func tokenByte(c byte, first bool) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', c == '*':
		return true
	case first:
		return false
	}
	return '0' <= c && c <= '9' || strings.IndexByte("!#$%&'+-.^_`|~:/", c) >= 0
}

// itemParams reports whether s is the parameters of an item, and nothing else.
func itemParams(s string) bool {
	for s != "" {
		if s[0] != ';' {
			return false
		}
		s = strings.TrimLeft(s[1:], " ")
		n := 0
		for n < len(s) && ('a' <= s[n] && s[n] <= 'z' || s[n] == '*' || n > 0 && ('0' <= s[n] && s[n] <= '9' || strings.IndexByte("_-.", s[n]) >= 0)) {
			n++
		}
		if n == 0 {
			return false
		}
		if s = s[n:]; s == "" || s[0] != '=' {
			continue
		}
		if n = bareItem(s[1:]); n == 0 {
			return false
		}
		s = s[1+n:]
	}
	return true
}

// bareItem is the length of the value that s begins with, 0 if there is none.
func bareItem(s string) int {
	if s == "" {
		return 0
	}
	switch c := s[0]; {
	case c == '"':
		for i := 1; i < len(s); i++ {
			switch {
			case s[i] == '"':
				return i + 1
			case s[i] == '\\':
				if i++; i == len(s) || s[i] != '"' && s[i] != '\\' {
					return 0
				}
			case s[i] < ' ' || s[i] > '~':
				return 0
			}
		}
		return 0
	case c == ':':
		n := strings.IndexByte(s[1:], ':')
		if n < 0 || strings.Trim(s[1:1+n], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") != "" {
			return 0
		}
		return n + 2
	case c == '?':
		if len(s) > 1 && (s[1] == '0' || s[1] == '1') {
			return 2
		}
		return 0
	case c == '-' || '0' <= c && c <= '9':
		n, dot, digits := 0, -1, 0
		if c == '-' {
			n = 1
		}
		for ; n < len(s) && ('0' <= s[n] && s[n] <= '9' || s[n] == '.' && dot < 0 && digits > 0); n++ {
			if s[n] == '.' {
				if dot = digits; dot > 12 {
					return 0
				}
			} else {
				digits++
			}
		}
		if digits == 0 || dot < 0 && digits > 15 || dot >= 0 && (digits == dot || digits-dot > 3) {
			return 0
		}
		return n
	case tokenByte(c, true):
		n := 1
		for n < len(s) && tokenByte(s[n], false) {
			n++
		}
		return n
	}
	return 0
}

type embedderKey struct{}

type embedder struct{ policy, origin string }

// WithEmbedder says for the requests made with ctx which embedder policy the page
// has that makes them, and its origin.
func WithEmbedder(ctx context.Context, policy, origin string) context.Context {
	return context.WithValue(ctx, embedderKey{}, embedder{policy, origin})
}

func embedderOf(ctx context.Context) embedder {
	e, _ := ctx.Value(embedderKey{}).(embedder)
	return e
}

// BlockedError is that an answer may not be used by the page that asked, by its
// Cross-Origin-Resource-Policy or for want of one.
type BlockedError struct{ Reason string }

func (e *BlockedError) Error() string { return "net::" + e.Code() }

// Code is Chromium's name of the error, without net::.
func (e *BlockedError) Code() string { return "ERR_BLOCKED_BY_RESPONSE." + e.Reason }

// Why it is blocked, as Chromium has it.
const (
	NotSameOrigin       = "NotSameOrigin"
	NotSameSite         = "NotSameSite"
	NotSameOriginByCOEP = "NotSameOriginAfterDefaultedToSameOriginByCoep"
	FrameNeedsCOEP      = "CoepFrameResourceNeedsCoepHeader"
	SandboxedOpener     = "CoopSandboxedIFrameCannotNavigateToCoopPage"
)

// CheckResource checks the Cross-Origin-Resource-Policy of an answer from u, which
// a page of origin asked for without CORS, or for a frame in it (navigates).
// credentials says that cookies could go with the request, and policy is the page's
// embedder policy (IsBlockedInternal in cross_origin_resource_policy.cc).
func CheckResource(h http.Header, u *url.URL, origin, policy string, navigates, credentials bool) error {
	if origin == "" || navigates && policy == "" {
		return nil // the browser's own request, or a frame, which only a policy checks
	}
	has := strings.Trim(strings.Join(h.Values("Cross-Origin-Resource-Policy"), ", "), " \t")
	reason := NotSameOrigin
	switch has {
	case "same-origin", "same-site":
	case "cross-origin":
		return nil
	default:
		if policy == "" || policy == Credentialless && !navigates && !credentials {
			return nil
		}
		has, reason = "same-origin", NotSameOriginByCOEP
	}
	if to := Origin(u); to == origin && to != "null" {
		return nil
	}
	if has == "same-origin" {
		return &BlockedError{reason}
	}
	from, err := url.Parse(origin)
	if err == nil && from.Host != "" && !isIP(from) && !isIP(u) && cookies.RegistrableDomain(from.Hostname()) == cookies.RegistrableDomain(u.Hostname()) && (from.Scheme == "https" || u.Scheme != "https") {
		return nil
	}
	return &BlockedError{NotSameSite}
}

// answered checks what a hop of a request brought.
func (m *reqMeta) answered(ctx context.Context, res *http.Response) error {
	if m.crossing != nil {
		return m.crossing.answered(res)
	}
	if e := embedderOf(ctx); e.policy != "" && m.mode == "navigate" && inFrame(m.dest) && res.Request != nil {
		return CheckResource(res.Header, res.Request.URL, e.origin, e.policy, true, true)
	}
	return nil
}

// inFrame reports whether a request for dest brings a document into a page.
func inFrame(dest string) bool {
	switch dest {
	case "iframe", "frame", "embed", "object":
		return true
	}
	return false
}

func isIP(u *url.URL) bool { return net.ParseIP(strings.Trim(u.Hostname(), "[]")) != nil }

// ReportTo is the parameter report-to of a header that EmbedderPolicy or OpenerPolicy
// reads, or "".
func ReportTo(h http.Header, name string) string {
	if headerToken(h, name) == "" {
		return ""
	}
	s := strings.Trim(strings.Join(h.Values(name), ", "), " ")
	to := ""
	for { // it is known to be well-formed
		i := strings.IndexByte(s, ';')
		if i < 0 {
			return to
		}
		s = strings.TrimLeft(s[i+1:], " ")
		n := strings.IndexAny(s, ";=")
		if n < 0 || s[n] == ';' {
			continue
		}
		key := s[:n]
		s = s[n+1:]
		n = bareItem(s)
		if key == "report-to" {
			if to = ""; s[0] == '"' {
				to = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(s[1 : n-1])
			}
		}
		s = s[n:]
	}
}
