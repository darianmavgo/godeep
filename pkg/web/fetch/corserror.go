package fetch

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// CORSError is ErrCORS with the reason that Chromium gives in its console
// (blink's cors_error_string.cc).
type CORSError struct {
	Reason    string
	Preflight bool     // the question before the request was refused
	At        *url.URL // the hop that was refused, if known
	header    bool     // the server sent a bad header
	creds     bool     // it is about the credentials mode
}

func (e *CORSError) Error() string { return ErrCORS.Error() + ": " + e.why() }
func (e *CORSError) Unwrap() error { return ErrCORS }

func (e *CORSError) why() string {
	if e.Preflight {
		return "Response to preflight request doesn't pass access control check: " + e.Reason
	}
	return e.Reason
}

func corsf(format string, a ...any) *CORSError { return &CORSError{Reason: fmt.Sprintf(format, a...)} }

// refusedAt notes the hop that err is about.
func refusedAt(err error, u *url.URL, preflight bool) error {
	if e := (*CORSError)(nil); errors.As(err, &e) {
		e.At, e.Preflight = u, e.Preflight || preflight
	}
	return err
}

// asShown is a header's value as the console shows it.
func asShown(v string) string {
	var b strings.Builder
	for _, c := range []byte(v) {
		if c >= ' ' && c < 0x7f {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "\\u%04X", c)
		}
	}
	return b.String()
}

// CORSMessage is what Chromium's console says of a request that another site
// refused. kind is "fetch", "xmlhttprequest" or what else asked for from.
func CORSMessage(err error, kind, from, origin string) string {
	name, at, moved, why := kind, from, "", strings.TrimPrefix(err.Error(), ErrCORS.Error()+": ")
	if kind == "xmlhttprequest" {
		name = "XMLHttpRequest"
	}
	var local localNetworkError
	if e := (*CORSError)(nil); errors.As(err, &e) {
		why = e.why()
		switch {
		case e.header && kind == "fetch":
			why += " Have the server send the header with a valid value."
		case e.creds && kind == "xmlhttprequest":
			why += " The credentials mode of requests initiated by the XMLHttpRequest is controlled by the withCredentials attribute."
		}
		if e.At != nil {
			if u, err := url.Parse(from); err != nil || u.String() != e.At.String() {
				at, moved = e.At.String(), "(redirected from '"+from+"') "
			}
		}
	} else if errors.As(err, &local) {
		why = strings.TrimPrefix(local.Error(), ErrCORS.Error()+": ")
	}
	return "Access to " + name + " at '" + at + "' " + moved + "from origin '" + origin + "' has been " + ErrCORS.Error() + ": " + why
}

// Status is the reason as the DevTools protocol names it (Network.CorsErrorStatus),
// with what the server sent or didn't allow. It goes by the texts of corsf.
func (e *CORSError) Status() (code, parameter string) {
	for _, c := range []struct{ start, code, before, after string }{
		{"Cross origin requests are not allowed", "DisallowedByMode", "", ""},
		{"Redirect location", "RedirectContainsCredentials", "location '", "' contains"},
		{"Method ", "MethodDisallowedByPreflightResponse", "Method ", " is not allowed"},
		{"Request header field", "HeaderDisallowedByPreflightResponse", "field ", " is not allowed"},
		{"It does not have HTTP ok status", "PreflightInvalidStatus", "", ""},
		{"Redirect is not allowed", "PreflightDisallowedRedirect", "", ""},
		{"No 'Access-Control-Allow-Origin'", "MissingAllowOriginHeader", "", ""},
		{"The value of the 'Access-Control-Allow-Origin'", "WildcardOriginNotAllowed", "", ""},
		{"The 'Access-Control-Allow-Origin' header has a value", "AllowOriginMismatch", "a value '", "' that is"},
		{"The 'Access-Control-Allow-Origin' header contains multiple", "MultipleAllowOriginValues", "values '", "', but"},
		{"The 'Access-Control-Allow-Origin' header contains the invalid", "InvalidAllowOriginValue", "value '", "'."},
		{"The value of the 'Access-Control-Allow-Credentials'", "InvalidAllowCredentials", "response is '", "' which"},
	} {
		if !strings.HasPrefix(e.Reason, c.start) {
			continue
		}
		if code = c.code; e.Preflight {
			switch code {
			case "MissingAllowOriginHeader", "WildcardOriginNotAllowed", "AllowOriginMismatch", "MultipleAllowOriginValues", "InvalidAllowOriginValue", "InvalidAllowCredentials":
				code = "Preflight" + code
			}
		}
		if c.before != "" {
			_, rest, _ := strings.Cut(e.Reason, c.before)
			if i := strings.LastIndex(rest, c.after); i >= 0 {
				parameter = rest[:i]
			}
		}
		return code, parameter
	}
	return "InvalidResponse", ""
}
