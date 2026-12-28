package fetch

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ReportEndpoint is an address that a document names for reports about it.
type ReportEndpoint struct{ Group, URL string }

// ReportEndpoints reads the header Reporting-Endpoints of a document at self, by the
// names of the groups (reporting_header_parser.cc). Only what goes over a secure
// connection has any, and only such an address is one.
func ReportEndpoints(h http.Header, self *url.URL) []ReportEndpoint {
	if self == nil || self.Scheme != "https" && self.Scheme != "wss" {
		return nil
	}
	of := stringDict(strings.Join(h.Values("Reporting-Endpoints"), ", "))
	var out []ReportEndpoint
	for _, group := range slices.Sorted(maps.Keys(of)) {
		u, err := url.Parse(of[group])
		if err != nil {
			continue
		}
		if strings.HasPrefix(of[group], "/") && !strings.HasPrefix(of[group], "//") {
			u = self.ResolveReference(u)
		}
		if u.Host == "" || u.Scheme != "https" && u.Scheme != "wss" {
			continue
		}
		if u.Path == "" {
			u.Path = "/"
		}
		out = append(out, ReportEndpoint{group, u.String()})
	}
	return out
}

// stringDict reads a header that is a structured dictionary (RFC 9651) with nothing but
// strings in it. It is nil for another one.
func stringDict(s string) map[string]string {
	out := map[string]string{}
	for s = strings.Trim(s, " "); s != ""; {
		n := 0
		for n < len(s) && ('a' <= s[n] && s[n] <= 'z' || s[n] == '*' || n > 0 && ('0' <= s[n] && s[n] <= '9' || strings.IndexByte("_-.", s[n]) >= 0)) {
			n++
		}
		if n == 0 || n+1 >= len(s) || s[n] != '=' || s[n+1] != '"' {
			return nil
		}
		key := s[:n]
		s = s[n+1:]
		if n = bareItem(s); n == 0 {
			return nil
		}
		out[key] = unquoted(s[:n])
		s = s[n:]
		end := memberEnd(s)
		if !itemParams(strings.TrimRight(s[:end], " \t")) {
			return nil
		}
		if s = s[end:]; s == "" {
			break
		}
		if s = strings.TrimLeft(s[1:], " \t"); s == "" { // a comma with nothing after it
			return nil
		}
	}
	return out
}

// memberEnd is where the parameters that s begins with end: at a comma that is in no
// string, or at the end.
func memberEnd(s string) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ',':
			return i
		case '"':
			if n := bareItem(s[i:]); n > 0 {
				i += n - 1
			}
		}
	}
	return len(s)
}
